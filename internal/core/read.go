package core

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"charm.land/fantasy"

	"github.com/mark3labs/kit/internal/media"
)

type readArgs struct {
	Path   string `json:"path"`
	Offset int    `json:"offset,omitempty"`
	Limit  int    `json:"limit,omitempty"`
}

// NewReadTool creates the read core tool.
func NewReadTool(opts ...ToolOption) fantasy.AgentTool {
	cfg := ApplyOptions(opts)
	return &coreTool{
		info: fantasy.ToolInfo{
			Name:        "read",
			Description: "Read the contents of a file. Output is truncated to 2000 lines or 50KB. Use offset/limit for large files. Use offset to continue reading until complete. Image files (PNG, JPEG, GIF, WebP) are returned as viewable images; offset and limit do not apply to them.",
			Parameters: map[string]any{
				"path": map[string]any{
					"type":        "string",
					"description": "Path to the file to read (relative or absolute)",
				},
				"offset": map[string]any{
					"type":        "number",
					"description": "Line number to start reading from (1-indexed)",
				},
				"limit": map[string]any{
					"type":        "number",
					"description": "Maximum number of lines to read",
				},
			},
			Required: []string{"path"},
			Parallel: true,
		},
		handler: func(ctx context.Context, call fantasy.ToolCall) (fantasy.ToolResponse, error) {
			return executeReadFS(ctx, call, cfg.WorkDir, cfg.ImageLimits, cfg.FileSystem)
		},
	}
}

// executeReadFS reads text files through an optional FileSystem; nil uses local disk.
// Images are always read from the local disk.
func executeReadFS(ctx context.Context, call fantasy.ToolCall, workDir string, imageLimits media.Limits, fs FileSystem) (fantasy.ToolResponse, error) {
	if err := ctx.Err(); err != nil {
		return fantasy.ToolResponse{}, err
	}
	var args readArgs
	if err := parseArgs(call.Input, &args); err != nil {
		return fantasy.NewTextErrorResponse("path parameter is required"), nil
	}
	if args.Path == "" {
		return fantasy.NewTextErrorResponse("path parameter is required"), nil
	}

	absPath, err := resolvePathWithWorkDir(args.Path, workDir)
	if err != nil {
		return fantasy.NewTextErrorResponse(fmt.Sprintf("invalid path: %v", err)), nil
	}

	// Check if path is a directory
	info, err := os.Stat(absPath)
	if err != nil {
		// A FileSystem can hold files that are not on disk, such as a new
		// file in an unsaved editor buffer. Ask it before giving up.
		if fs != nil {
			if resp, ok, fsErr := readFromFileSystem(ctx, fs, absPath, args); fsErr == nil && ok {
				return resp, nil
			}
		}
		return fantasy.NewTextErrorResponse(fmt.Sprintf("cannot access '%s': %v", args.Path, err)), nil
	}

	if info.IsDir() {
		return fantasy.NewTextErrorResponse(fmt.Sprintf("'%s' is a directory, not a file. Use the ls tool to list directory contents.", args.Path)), nil
	}

	if fs != nil && !looksLikeImage(absPath) {
		resp, _, err := readFromFileSystem(ctx, fs, absPath, args)
		if err != nil {
			return fantasy.NewTextErrorResponse(fmt.Sprintf("failed to read file: %v", err)), nil
		}
		return resp, nil
	}

	// Open the file once: sniff the leading bytes to detect images, then either
	// read the image payload or stream text lines without loading the entire
	// file into memory.
	f, err := os.Open(absPath)
	if err != nil {
		return fantasy.NewTextErrorResponse(fmt.Sprintf("failed to read file: %v", err)), nil
	}
	defer func() { _ = f.Close() }()

	headerBuf := make([]byte, sniffLen)
	n, readErr := io.ReadFull(f, headerBuf)
	if readErr != nil && !errors.Is(readErr, io.ErrUnexpectedEOF) && !errors.Is(readErr, io.EOF) {
		return fantasy.NewTextErrorResponse(fmt.Sprintf("failed to read file: %v", readErr)), nil
	}
	header := headerBuf[:n]

	if media.DetectMediaType(header, absPath) != "" {
		// Reject an oversized image before loading the rest into memory.
		if info.Size() > media.IngestLimitBytes {
			return fantasy.NewTextErrorResponse(fmt.Sprintf(
				"'%s' is %d bytes, above the %d byte image limit",
				args.Path, info.Size(), media.IngestLimitBytes)), nil
		}
		var imgBuf bytes.Buffer
		if info.Size() > int64(len(header)) {
			imgBuf.Grow(int(info.Size()))
		}
		imgBuf.Write(header)
		if !errors.Is(readErr, io.EOF) && !errors.Is(readErr, io.ErrUnexpectedEOF) {
			if _, err := io.Copy(&imgBuf, f); err != nil {
				return fantasy.NewTextErrorResponse(fmt.Sprintf("failed to read file: %v", err)), nil
			}
		}
		if resp, ok := readImage(imgBuf.Bytes(), absPath, args.Path, imageLimits); ok {
			return resp, nil
		}
		return formatReadText(imgBuf.String(), args), nil
	}

	var stream io.Reader = bytes.NewReader(header)
	if !errors.Is(readErr, io.EOF) && !errors.Is(readErr, io.ErrUnexpectedEOF) {
		stream = io.MultiReader(bytes.NewReader(header), f)
	}
	resp, err := formatReadStream(bufio.NewReaderSize(stream, 64*1024), args)
	if err != nil {
		return fantasy.NewTextErrorResponse(fmt.Sprintf("failed to read file: %v", err)), nil
	}
	return resp, nil
}

// formatReadStream streams lines from r without buffering the full file in
// memory, preserving the line numbering and truncation semantics of
// formatReadText.
func formatReadStream(r *bufio.Reader, args readArgs) (fantasy.ToolResponse, error) {
	offset := 0
	if args.Offset > 0 {
		offset = args.Offset - 1
	}

	maxLines := defaultMaxLines
	if args.Limit > 0 {
		maxLines = min(args.Limit, defaultMaxLines)
	}

	var (
		result       strings.Builder
		scratch      []byte
		totalLines   int
		keptLines    int
		hitByteLimit bool
		reachedEOF   bool
		numBuf       [24]byte
	)

	// Skip lines before offset without retaining their bytes.
	for totalLines < offset {
		skipped, eof, err := skipStreamLine(r)
		if err != nil {
			return fantasy.ToolResponse{}, err
		}
		if skipped {
			totalLines++
		}
		if eof {
			reachedEOF = true
			break
		}
	}

	if reachedEOF {
		return fantasy.NewTextResponse(fmt.Sprintf("offset %d exceeds file length (%d lines)", args.Offset, totalLines)), nil
	}

	// Read up to maxLines lines, capping per-line length and total buffered
	// bytes to avoid large allocations on huge files.
	for keptLines < maxLines {
		lineNum := offset + keptLines + 1
		num := strconv.AppendInt(numBuf[:0], int64(lineNum), 10)
		prefixLen := len(num) + 2 // "<num>: "
		maxContent := max(defaultMaxLineLen-prefixLen, 0)

		line, extraBytes, eof, err := readStreamLine(r, maxContent, scratch[:0])
		if err != nil {
			return fantasy.ToolResponse{}, err
		}
		scratch = line
		totalLines++

		if !hitByteLimit {
			result.Write(num)
			result.WriteString(": ")
			result.Write(line)
			if extraBytes > 0 {
				fmt.Fprintf(&result, "... [%d chars truncated]", extraBytes)
			}
			result.WriteByte('\n')
			if result.Len() > defaultMaxBytes {
				hitByteLimit = true
			}
		}
		keptLines++

		if eof {
			reachedEOF = true
			break
		}
		if hitByteLimit {
			break
		}
	}

	// Count remaining lines using a fixed buffer (zero heap allocations) so
	// the footer reports accurate total line counts.
	if !reachedEOF {
		remaining, err := countRemainingLines(r)
		if err != nil {
			return fantasy.ToolResponse{}, err
		}
		totalLines += remaining
	}

	output := result.String()
	if len(output) > defaultMaxBytes {
		windowLines := min(totalLines-offset, maxLines)
		output = output[:defaultMaxBytes]
		if idx := strings.LastIndex(output, "\n"); idx >= 0 {
			output = output[:idx]
		}
		keptLines = strings.Count(output, "\n") + 1
		output += fmt.Sprintf("\n[truncated %d/%d lines, showing first %d lines]", windowLines-keptLines, windowLines, keptLines)
	}

	if keptLines < totalLines-offset {
		output += fmt.Sprintf("\n[showing lines %d-%d of %d total. Use offset=%d to continue reading]",
			offset+1, offset+keptLines, totalLines, offset+keptLines+1)
	}

	return fantasy.NewTextResponse(output), nil
}

// skipStreamLine consumes one '\n'-delimited line from r without retaining it.
// Returns (true, eof, nil) when a line (possibly empty at EOF) was consumed.
func skipStreamLine(r *bufio.Reader) (bool, bool, error) {
	for {
		_, err := r.ReadSlice('\n')
		if err == nil {
			return true, false, nil
		}
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		if errors.Is(err, io.EOF) {
			return true, true, nil
		}
		return false, false, err
	}
}

// readStreamLine reads one '\n'-delimited line from r, keeping at most
// maxBytes bytes in dst and returning the number of discarded trailing bytes.
func readStreamLine(r *bufio.Reader, maxBytes int, dst []byte) (line []byte, extraBytes int, eof bool, err error) {
	for {
		chunk, rerr := r.ReadSlice('\n')
		hasNL := len(chunk) > 0 && chunk[len(chunk)-1] == '\n'
		data := chunk
		if hasNL {
			data = chunk[:len(chunk)-1]
		}

		if len(dst) < maxBytes {
			rem := maxBytes - len(dst)
			if len(data) > rem {
				dst = append(dst, data[:rem]...)
				extraBytes += len(data) - rem
			} else {
				dst = append(dst, data...)
			}
		} else {
			extraBytes += len(data)
		}

		if rerr == nil {
			return dst, extraBytes, false, nil
		}
		if errors.Is(rerr, bufio.ErrBufferFull) {
			continue
		}
		if errors.Is(rerr, io.EOF) {
			return dst, extraBytes, true, nil
		}
		return dst, extraBytes, false, rerr
	}
}

// countRemainingLines counts how many lines remain in r starting from the
// current position, matching strings.Split(rest, "\n") semantics.
func countRemainingLines(r *bufio.Reader) (int, error) {
	var buf [32 * 1024]byte
	newlines := 0
	for {
		n, err := r.Read(buf[:])
		if n > 0 {
			newlines += bytes.Count(buf[:n], []byte{'\n'})
		}
		if errors.Is(err, io.EOF) {
			return newlines + 1, nil
		}
		if err != nil {
			return 0, err
		}
	}
}

// readFromFileSystem reads text through fs, using RangeFileSystem when
// available to request only the needed line window plus one lookahead line so
// large files do not cross the transport whole.
func readFromFileSystem(ctx context.Context, fs FileSystem, absPath string, args readArgs) (fantasy.ToolResponse, bool, error) {
	if rfs, ok := fs.(RangeFileSystem); ok {
		startLine := 1
		if args.Offset > 0 {
			startLine = args.Offset
		}
		maxLines := defaultMaxLines
		if args.Limit > 0 {
			maxLines = min(args.Limit, defaultMaxLines)
		}
		// Request one extra line to detect whether more lines remain after the
		// requested window.
		text, err := rfs.ReadTextFileRange(ctx, absPath, startLine, maxLines+1)
		if err != nil {
			return fantasy.ToolResponse{}, false, err
		}
		return formatReadRangeText(text, startLine, maxLines), true, nil
	}
	text, err := fs.ReadTextFile(ctx, absPath)
	if err != nil {
		return fantasy.ToolResponse{}, false, err
	}
	return formatReadText(text, args), true, nil
}

// formatReadRangeText numbers lines for a pre-sliced window starting at the
// 1-based startLine. The caller requested maxLines+1 lines; if more than
// maxLines lines are present, hasMore is true and a continuation hint is
// appended.
//
// Line splitting preserves trailing empty lines accurately: each line in text
// that is terminated by '\n' produces one line (so "a\n" is 1 line ["a"],
// "a\n\n" is 2 lines ["a", ""], and "a\n\nb\n" sliced to 2 lines is "a\n\n" ->
// 2 lines ["a", ""]). An empty string is 0 lines.
func formatReadRangeText(text string, startLine, maxLines int) fantasy.ToolResponse {
	if text == "" {
		if startLine > 1 {
			return fantasy.NewTextResponse(fmt.Sprintf("offset %d exceeds file length", startLine))
		}
		return fantasy.NewTextResponse("1: \n")
	}
	lines := splitRangeLines(text)
	hasMore := false
	if len(lines) > maxLines {
		hasMore = true
		lines = lines[:maxLines]
	}

	var result strings.Builder
	for i, line := range lines {
		fmt.Fprintf(&result, "%d: %s\n", startLine+i, line)
	}

	tr := truncateHead(result.String(), 0, defaultMaxBytes)
	shown := min(len(lines), tr.Kept)
	if hasMore || shown < len(lines) {
		tr.Content += fmt.Sprintf("\n[showing lines %d-%d (more lines available). Use offset=%d to continue reading]",
			startLine, startLine+shown-1, startLine+shown)
	}
	return fantasy.NewTextResponse(tr.Content)
}

// splitRangeLines splits a line-terminated window into individual lines.
// Unlike strings.Split, it strips only the single trailing '\n' terminator of
// the last line (if present) so an explicit blank line followed by '\n'
// (e.g. "a\n\n") is preserved as ["a", ""] rather than collapsed to ["a"].
func splitRangeLines(text string) []string {
	text = strings.TrimSuffix(text, "\n")
	return strings.Split(text, "\n")
}

// formatReadText numbers the lines of a text file and applies the offset
// and limit of the read arguments.
func formatReadText(text string, args readArgs) fantasy.ToolResponse {
	lines := strings.Split(text, "\n")
	totalLines := len(lines)

	// Apply offset (1-indexed)
	offset := 0
	if args.Offset > 0 {
		offset = args.Offset - 1
		if offset >= totalLines {
			return fantasy.NewTextResponse(fmt.Sprintf("offset %d exceeds file length (%d lines)", args.Offset, totalLines))
		}
		lines = lines[offset:]
	}

	// Apply limit
	maxLines := defaultMaxLines
	if args.Limit > 0 {
		maxLines = args.Limit
	}
	if len(lines) > maxLines {
		lines = lines[:maxLines]
	}

	// Number lines
	var result strings.Builder
	for i, line := range lines {
		lineNum := offset + i + 1
		fmt.Fprintf(&result, "%d: %s\n", lineNum, line)
	}

	output := result.String()
	tr := truncateHead(output, 0, defaultMaxBytes)

	// Add truncation notice. truncateHead can keep fewer lines than lines has.
	shown := min(len(lines), tr.Kept)
	if shown < totalLines-offset {
		tr.Content += fmt.Sprintf("\n[showing lines %d-%d of %d total. Use offset=%d to continue reading]",
			offset+1, offset+shown, totalLines, offset+shown+1)
	}

	return fantasy.NewTextResponse(tr.Content)
}

// sniffLen is the number of leading bytes read to detect an image signature.
// It matches what http.DetectContentType inspects.
const sniffLen = 512

// looksLikeImage reports whether the file at path is a supported image,
// judged by its first bytes and, as a fallback, its extension. It reads at
// most sniffLen bytes, so it is safe to call on a file of any size.
func looksLikeImage(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		// The full read will report the error; judge by name meanwhile.
		return media.IsImageExt(path)
	}
	defer func() { _ = f.Close() }()

	header := make([]byte, sniffLen)
	n, err := io.ReadFull(f, header)
	if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) && !errors.Is(err, io.EOF) {
		return media.IsImageExt(path)
	}
	return media.DetectMediaType(header[:n], path) != ""
}

// readImage returns an image tool response for content when content is a
// supported image. The second return value reports whether content was an
// image at all; when it is false the caller should fall back to text.
//
// A decode or budget failure still returns ok=true, with an error response,
// because falling through to the text path would emit binary noise.
func readImage(content []byte, absPath, displayPath string, limits media.Limits) (fantasy.ToolResponse, bool) {
	if media.DetectMediaType(content, absPath) == "" {
		return fantasy.ToolResponse{}, false
	}
	res, err := media.Normalize(content, absPath, limits)
	if err != nil {
		return fantasy.NewTextErrorResponse(fmt.Sprintf("cannot read image '%s': %v", displayPath, err)), true
	}

	summary := fmt.Sprintf("Read image %s (%s, %dx%d, %d bytes)",
		displayPath, res.MediaType, res.Width, res.Height, len(res.Data))
	if res.Resized {
		summary += fmt.Sprintf(" [resized from %dx%d, %d bytes]",
			res.OriginalWidth, res.OriginalHeight, res.OriginalBytes)
	}

	resp := fantasy.NewImageResponse(res.Data, res.MediaType)
	resp.Content = summary
	return resp, true
}

// resolvePathWithWorkDir resolves a path to an absolute path relative to the
// given workDir. If workDir is empty, os.Getwd() is used. A relative workDir
// is itself resolved against os.Getwd(), so the result is always absolute
// (FileSystem backends require absolute paths).
func resolvePathWithWorkDir(path, workDir string) (string, error) {
	if filepath.IsAbs(path) {
		return filepath.Clean(path), nil
	}
	abs, err := filepath.Abs(filepath.Join(workDir, path))
	if err != nil {
		return "", fmt.Errorf("failed to resolve path: %w", err)
	}
	return abs, nil
}
