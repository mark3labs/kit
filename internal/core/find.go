package core

import (
	"context"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"

	"charm.land/fantasy"
)

type findArgs struct {
	Pattern string `json:"pattern"`
	Path    string `json:"path,omitempty"`
	Limit   int    `json:"limit,omitempty"`
}

// NewFindTool creates the find core tool.
func NewFindTool(opts ...ToolOption) fantasy.AgentTool {
	cfg := ApplyOptions(opts)
	return &coreTool{
		info: fantasy.ToolInfo{
			Name:        "find",
			Description: "Search for files by glob pattern. Returns matching file paths relative to the search directory. Respects .gitignore. Output is truncated to 1000 results or 50KB.",
			Parameters: map[string]any{
				"pattern": map[string]any{
					"type":        "string",
					"description": "Glob pattern to match files, e.g. '*.ts', '**/*.json', or 'src/**/*.spec.ts'",
				},
				"path": map[string]any{
					"type":        "string",
					"description": "Directory to search in (default: current directory)",
				},
				"limit": map[string]any{
					"type":        "number",
					"description": "Maximum number of results (default: 1000)",
				},
			},
			Required: []string{"pattern"},
			Parallel: true,
		},
		handler: func(ctx context.Context, call fantasy.ToolCall) (fantasy.ToolResponse, error) {
			return executeFind(ctx, call, cfg.WorkDir)
		},
	}
}

func executeFind(ctx context.Context, call fantasy.ToolCall, workDir string) (fantasy.ToolResponse, error) {
	var args findArgs
	if err := parseArgs(call.Input, &args); err != nil {
		return fantasy.NewTextErrorResponse("pattern parameter is required"), nil
	}
	if args.Pattern == "" {
		return fantasy.NewTextErrorResponse("pattern parameter is required"), nil
	}

	limit := 1000
	if args.Limit > 0 {
		limit = args.Limit
	}

	searchPath := "."
	if args.Path != "" {
		resolved, err := resolvePathWithWorkDir(args.Path, workDir)
		if err != nil {
			return fantasy.NewTextErrorResponse(fmt.Sprintf("invalid path: %v", err)), nil
		}
		searchPath = resolved
	} else if workDir != "" {
		searchPath = workDir
	}

	// Try fd first (faster, respects .gitignore by default)
	result, err := findWithFd(ctx, args.Pattern, searchPath, limit)
	if err == nil {
		return result, nil
	}

	// Fall back to find + globbing
	return findWithFind(ctx, args.Pattern, searchPath, limit)
}

func findWithFd(ctx context.Context, pattern, searchPath string, limit int) (fantasy.ToolResponse, error) {
	fdArgs := []string{
		"--glob",
		"--hidden",
		"--max-results", strconv.Itoa(limit),
	}

	pattern, hasDir := splitFindPattern(pattern)
	if hasDir {
		// With --full-path, fd matches the absolute path, with symlinks in
		// the search directory resolved.
		root, err := filepath.Abs(searchPath)
		if err == nil {
			root, err = filepath.EvalSymlinks(root)
		}
		if err != nil {
			return fantasy.ToolResponse{}, fmt.Errorf("fd failed: %w", err)
		}
		// fd ignores case when the pattern has no uppercase letter. The
		// letters of the search directory must not change that.
		if pattern == strings.ToLower(pattern) {
			fdArgs = append(fdArgs, "--ignore-case")
		}
		// As in the find fallback, "src/*" lists files, not directories.
		fdArgs = append(fdArgs, "--full-path", "--type", "f")
		pattern = globQuote(strings.TrimSuffix(filepath.ToSlash(root), "/")) + "/" + pattern
	}
	fdArgs = append(fdArgs, pattern, ".") // search current or specified path

	res := runCommandBoundedLines(ctx, "fd", searchPath, fdArgs, limit, defaultMaxBytes, defaultMaxLineLen)
	if res.err != nil {
		return fantasy.ToolResponse{}, fmt.Errorf("fd failed: %w: %s", res.err, res.stderr)
	}

	if res.lines == 0 {
		return fantasy.NewTextResponse("No files found."), nil
	}

	return fantasy.NewTextResponse(formatBoundedOutput(res)), nil
}

func findWithFind(ctx context.Context, pattern, searchPath string, limit int) (fantasy.ToolResponse, error) {
	// Use find with -name for simple patterns
	pattern, hasDir := splitFindPattern(pattern)
	findArgs := []string{searchPath, "-name", pattern, "-type", "f"}
	if hasDir {
		// In find -path, "*" also matches "/", so use -regex. It matches the
		// whole path, which starts with searchPath.
		root := strings.TrimSuffix(searchPath, "/")
		findArgs = []string{searchPath, "-regex", findRegexQuote(root) + "/" + globToFindRegex(pattern), "-type", "f"}
	}

	res := runCommandBoundedLines(ctx, "find", "", findArgs, limit, defaultMaxBytes, defaultMaxLineLen)
	if res.lines == 0 {
		return fantasy.NewTextResponse("No files found."), nil
	}

	return fantasy.NewTextResponse(formatBoundedOutput(res)), nil
}

// splitFindPattern reports whether pattern must match the path relative to the
// search directory, and not only the file name. It removes a leading "**/"
// that is the only directory part: "**/*.json" finds the same files as "*.json".
func splitFindPattern(pattern string) (string, bool) {
	if name := strings.TrimPrefix(pattern, "**/"); name != "" && !strings.Contains(name, "/") {
		return name, false
	}
	return pattern, true
}

// globQuote returns a glob that matches path literally.
func globQuote(path string) string {
	var b strings.Builder
	for _, c := range []byte(path) {
		if strings.IndexByte(`*?[]{}\`, c) >= 0 {
			b.WriteString("[" + string(rune(c)) + "]")
		} else {
			b.WriteByte(c)
		}
	}
	return b.String()
}

// findRegexQuote returns a find -regex pattern that matches s literally. GNU
// and BSD find use different regex syntaxes; the result is valid in both.
func findRegexQuote(s string) string {
	var b strings.Builder
	for _, c := range []byte(s) {
		switch c {
		case '.', '*', '+', '?', '$', '[', ']':
			b.WriteString("[" + string(rune(c)) + "]")
		case '^', '\\':
			b.WriteString(`\` + string(rune(c)))
		default:
			b.WriteByte(c)
		}
	}
	return b.String()
}

// globToFindRegex converts a glob to a find -regex pattern. As in fd, "*" and
// "?" do not match "/", and "**" as a whole path element matches any number of
// directories, also none.
func globToFindRegex(glob string) string {
	var b strings.Builder
	for i := 0; i < len(glob); i++ {
		rest := glob[i:]
		// A "]" that is the first member of a class does not close it.
		classMin := 2
		if strings.HasPrefix(rest, "[!") || strings.HasPrefix(rest, "[^") {
			classMin = 3
		}
		atStart := i == 0 || glob[i-1] == '/'
		switch {
		case atStart && strings.HasPrefix(rest, "**/"):
			b.WriteString(`\([^/]*/\)*`)
			i += len("**/") - 1
		case atStart && rest == "**":
			b.WriteString(".*")
			i++
		case rest[0] == '*':
			b.WriteString("[^/]*")
		case rest[0] == '?':
			b.WriteString("[^/]")
		case rest[0] == '[' && len(rest) > classMin && strings.Contains(rest[classMin:], "]"):
			end := classMin + strings.Index(rest[classMin:], "]")
			class := rest[1:end]
			if class[0] == '!' {
				class = "^" + class[1:]
			}
			b.WriteString("[" + class + "]")
			i += end
		case rest[0] == '\\' && len(rest) > 1:
			b.WriteString(findRegexQuote(rest[1:2]))
			i++
		default:
			b.WriteString(findRegexQuote(rest[:1]))
		}
	}
	return b.String()
}
