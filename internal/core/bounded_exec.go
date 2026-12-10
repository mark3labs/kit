package core

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strings"
	"syscall"
)

const maxBoundedStderrBytes = 8 * 1024

// cappedBuffer captures at most limit bytes written to it and discards the rest.
type cappedBuffer struct {
	buf   bytes.Buffer
	limit int
}

func (c *cappedBuffer) Write(p []byte) (int, error) {
	rem := c.limit - c.buf.Len()
	if rem > 0 {
		if len(p) > rem {
			c.buf.Write(p[:rem])
		} else {
			c.buf.Write(p)
		}
	}
	return len(p), nil
}

func (c *cappedBuffer) String() string {
	return c.buf.String()
}

type boundedCommandResult struct {
	content   string
	stderr    string
	lines     int
	truncated bool
	started   bool
	err       error
}

// runCommandBoundedLines executes name with args and streams stdout line by
// line, keeping at most maxLines lines and maxBytes bytes of output and
// truncating any individual line longer than maxLineLen bytes. Once either
// limit is exceeded, the child process is cancelled immediately so large
// repositories do not buffer megabytes of output or run to completion.
func runCommandBoundedLines(
	ctx context.Context,
	name, dir string,
	args []string,
	maxLines, maxBytes, maxLineLen int,
) boundedCommandResult {
	if maxLines <= 0 {
		maxLines = defaultMaxLines
	}
	if maxBytes <= 0 {
		maxBytes = defaultMaxBytes
	}
	if maxLineLen <= 0 {
		maxLineLen = defaultMaxLineLen
	}

	cmd := exec.CommandContext(ctx, name, args...)
	if dir != "" {
		cmd.Dir = dir
	}

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return boundedCommandResult{err: err}
	}
	stderr := &cappedBuffer{limit: maxBoundedStderrBytes}
	cmd.Stderr = stderr

	if err := cmd.Start(); err != nil {
		return boundedCommandResult{err: err}
	}

	reader := bufio.NewReaderSize(stdout, 64*1024)
	var (
		out       strings.Builder
		scratch   []byte
		kept      int
		truncated bool
	)

	for {
		line, more, eof, rerr := readCappedLine(reader, maxLineLen, scratch[:0])
		scratch = line
		if rerr != nil {
			break
		}
		// Skip the empty tail after a final newline at EOF.
		if eof && len(line) == 0 && !more {
			break
		}

		// Check if another line would exceed maxLines.
		if kept >= maxLines {
			truncated = true
			break
		}

		lineLen := len(line)
		if more {
			lineLen += 3 // "..."
		}
		addBytes := lineLen
		if kept > 0 {
			addBytes++ // "\n"
		}
		if out.Len()+addBytes > maxBytes {
			if kept == 0 {
				// Keep a clipped first line rather than returning empty output.
				keep := min(len(line), maxBytes)
				out.Write(line[:keep])
				kept = 1
			}
			truncated = true
			break
		}

		if kept > 0 {
			out.WriteByte('\n')
		}
		out.Write(line)
		if more {
			out.WriteString("...")
		}
		kept++

		if eof {
			break
		}
	}

	// Let Wait close stdout. Closing it here could send SIGPIPE before Kill.
	killedAtCap := truncated && cmd.Process.Kill() == nil

	waitErr := cmd.Wait()
	if truncated {
		// Cancellation after reaching the output cap is expected, unless the
		// caller's own context was cancelled.
		if ctx.Err() != nil {
			waitErr = ctx.Err()
		} else if exitErr, ok := errors.AsType[*exec.ExitError](waitErr); killedAtCap && ok {
			if status, ok := exitErr.Sys().(syscall.WaitStatus); ok && status.Signal() == syscall.SIGKILL {
				waitErr = nil
			}
		}
	}

	return boundedCommandResult{
		content:   out.String(),
		stderr:    stderr.String(),
		lines:     kept,
		truncated: truncated,
		started:   true,
		err:       waitErr,
	}
}

// readCappedLine reads one '\n'-delimited line from r, retaining at most
// maxBytes bytes in dst and draining any remaining bytes of the line without
// growing dst. truncated is true when bytes were discarded from the line.
func readCappedLine(r *bufio.Reader, maxBytes int, dst []byte) (line []byte, truncated bool, eof bool, err error) {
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
				truncated = true
			} else {
				dst = append(dst, data...)
			}
		} else if len(data) > 0 {
			truncated = true
		}

		if rerr == nil {
			return dst, truncated, false, nil
		}
		if errors.Is(rerr, bufio.ErrBufferFull) {
			continue
		}
		if errors.Is(rerr, io.EOF) {
			return dst, truncated, true, nil
		}
		return dst, truncated, false, rerr
	}
}

func formatBoundedOutput(res boundedCommandResult) string {
	if !res.truncated {
		return res.content
	}
	return res.content + fmt.Sprintf("\n[truncated: showing first %d lines]", res.lines)
}
