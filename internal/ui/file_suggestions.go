package ui

import (
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// FileSuggestion represents a single file, directory, or MCP resource
// suggestion for the @ autocomplete popup.
type FileSuggestion struct {
	// RelPath is the path relative to the search base (e.g. "cmd/kit/main.go")
	// or a display name for MCP resources (e.g. "mcp:server/resource-name").
	RelPath string
	// IsDir is true when the entry is a directory.
	IsDir bool
	// Score is the fuzzy match score (higher is better).
	Score int
	// IsMCPResource is true for MCP resource entries.
	IsMCPResource bool
	// MCPServerName is the MCP server name (set when IsMCPResource is true).
	MCPServerName string
	// MCPResourceURI is the MCP resource URI (set when IsMCPResource is true).
	MCPResourceURI string
	// MCPMIMEType is the MIME type hint from the MCP server.
	MCPMIMEType string
}

// maxFileSuggestions is the maximum number of file suggestions returned.
const maxFileSuggestions = 20

// fileListCache caches the result of listFiles() keyed by directory to avoid
// re-running git subprocesses on every keystroke during @file completion.
// Entries are treated as immutable once stored so readers do not need to copy
// the full slice on every keystroke.
var fileListCache fileListCacheState

type fileListCacheState struct {
	generation uint64 // changes when a cold lookup replaces the cache
	mu         sync.Mutex
	dir        string           // searchDir that produced the cached entries
	cwd        string           // cwd used for the git query
	entries    []FileSuggestion // immutable cached file list
	expireAt   time.Time        // when the cache entry expires
	refreshing bool             // true while a background refresh is in flight
}

// fileListCacheTTL controls how long a cached file list stays valid.
// During rapid typing the list is reused; after the TTL a background refresh
// runs so the UI thread never blocks on git while typing.
const fileListCacheTTL = 3 * time.Second

// getCachedFileList returns an immutable slice of files for searchDir. On a
// cold cache miss it loads synchronously; on TTL expiry for an already-cached
// directory it returns the cached slice immediately and refreshes in the
// background. Callers must not mutate the returned slice.
func getCachedFileList(searchDir, cwd string) []FileSuggestion {
	fileListCache.mu.Lock()
	now := time.Now()
	sameDir := fileListCache.dir == searchDir && fileListCache.cwd == cwd
	if sameDir && now.Before(fileListCache.expireAt) {
		entries := fileListCache.entries
		fileListCache.mu.Unlock()
		return entries
	}
	if sameDir && fileListCache.entries != nil {
		entries := fileListCache.entries
		if !fileListCache.refreshing {
			fileListCache.refreshing = true
			go refreshFileListCache(searchDir, cwd, fileListCache.generation)
		}
		fileListCache.mu.Unlock()
		return entries
	}
	fileListCache.mu.Unlock()

	// Cold miss or different directory — run lookup synchronously without
	// holding the lock.
	files := listFiles(searchDir, cwd)

	fileListCache.mu.Lock()
	fileListCache.generation++
	fileListCache.dir = searchDir
	fileListCache.cwd = cwd
	fileListCache.entries = files
	fileListCache.expireAt = time.Now().Add(fileListCacheTTL)
	fileListCache.refreshing = false
	fileListCache.mu.Unlock()
	return files
}

func refreshFileListCache(searchDir, cwd string, generation uint64) {
	fileListCache.finishRefresh(generation, listFiles(searchDir, cwd))
}

func (c *fileListCacheState) finishRefresh(generation uint64, files []FileSuggestion) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.generation != generation {
		return
	}
	c.entries = files
	c.expireAt = time.Now().Add(fileListCacheTTL)
	c.refreshing = false
}

// ExtractAtPrefix checks the current line for an @-file trigger at cursorCol.
// It returns:
//   - hasAt: true if a valid @ trigger was found
//   - prefix: the text after @ (possibly empty) that the user has typed so far
//   - startIdx: byte offset of the @ character in the line
//
// The @ must appear at the start of the line or after whitespace. Quoted paths
// are supported: @"path with spaces" — the returned prefix strips quotes.
func ExtractAtPrefix(line string, cursorCol int) (hasAt bool, prefix string, startIdx int) {
	if cursorCol > len(line) {
		cursorCol = len(line)
	}

	// Walk backwards from cursorCol to find the @ character.
	text := line[:cursorCol]

	// Find the last @ that is preceded by whitespace or is at position 0.
	atIdx := -1
	for i := len(text) - 1; i >= 0; i-- {
		if text[i] == '@' {
			// Must be at start of line or preceded by whitespace.
			if i == 0 || text[i-1] == ' ' || text[i-1] == '\t' {
				atIdx = i
				break
			}
		}
		// Stop scanning if we hit a space — the @ we want must be in the
		// current "word".
		if text[i] == ' ' || text[i] == '\t' {
			break
		}
	}

	if atIdx < 0 {
		return false, "", 0
	}

	raw := text[atIdx+1:]

	// Handle quoted paths: @"some path" — strip leading quote.
	if after, found := strings.CutPrefix(raw, `"`); found {
		raw = strings.TrimSuffix(after, `"`)
	}

	return true, raw, atIdx
}

// editTriggerPrefixes lists the command tokens (including trailing space)
// that activate the /edit fuzzy-file picker. Aliases come first so the
// longer alias "/edit " is matched before a hypothetical superset.
var editTriggerPrefixes = []string{"/edit ", "/ed "}

// ExtractEditPrefix detects when the input value is a single-line /edit (or
// alias) invocation and returns the path-portion the user has typed so far.
//
// Returns:
//   - cmdLen: byte offset where the path argument begins (i.e. length of
//     the matched command token, including its trailing space)
//   - pathPrefix: text the user has typed after the command token
//   - ok: true when the value matches one of the /edit triggers
//
// Multi-line values never match — /edit only makes sense as a single line.
func ExtractEditPrefix(value string) (cmdLen int, pathPrefix string, ok bool) {
	if strings.Contains(value, "\n") {
		return 0, "", false
	}
	for _, p := range editTriggerPrefixes {
		if strings.HasPrefix(value, p) {
			return len(p), value[len(p):], true
		}
	}
	return 0, "", false
}

// GetFileSuggestions returns file/directory suggestions matching the given
// prefix. It tries `git ls-files` first (fast, respects .gitignore), then
// falls back to a simple directory walk.
//
// If prefix contains a path separator the search is scoped to that
// subdirectory. For example, prefix "cmd/k" searches inside "cmd/" for
// entries matching "k".
func GetFileSuggestions(prefix string, cwd string) []FileSuggestion {
	// Resolve the base directory and filter query from the prefix.
	baseDir, query := splitPrefixPath(prefix)

	searchDir := cwd
	if baseDir != "" {
		candidate := resolveSearchDir(baseDir, cwd)
		if info, err := os.Stat(candidate); err == nil && info.IsDir() {
			searchDir = candidate
		} else {
			return nil // invalid base directory
		}
	}

	files := getCachedFileList(searchDir, cwd)
	if len(files) == 0 {
		return nil
	}

	return fuzzyFilterFiles(files, baseDir, prefix, query)
}

// splitPrefixPath separates a prefix like "cmd/kit/m" into
// baseDir="cmd/kit/" and query="m". If there is no separator the
// baseDir is empty and query is the full prefix.
func splitPrefixPath(prefix string) (baseDir, query string) {
	// Handle ~ expansion display (we keep it in the prefix for display
	// but resolve it when actually searching).
	idx := strings.LastIndex(prefix, "/")
	if idx < 0 {
		return "", prefix
	}
	return prefix[:idx+1], prefix[idx+1:]
}

// resolveSearchDir converts a baseDir from the prefix into an absolute path.
// Supports ~/, ../, and absolute paths.
func resolveSearchDir(baseDir, cwd string) string {
	// Expand ~/
	if strings.HasPrefix(baseDir, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, baseDir[2:])
		}
	}

	// Absolute paths
	if filepath.IsAbs(baseDir) {
		return filepath.Clean(baseDir)
	}

	// Relative to cwd
	return filepath.Join(cwd, baseDir)
}

// listFiles returns files and directories within searchDir, relative to that
// directory. Uses `git ls-files` when inside a git repo for speed and
// .gitignore awareness, otherwise falls back to os.ReadDir.
func listFiles(searchDir, cwd string) []FileSuggestion {
	// Try git ls-files first (fast, respects .gitignore).
	if files := listFilesGit(searchDir, cwd); files != nil {
		return files
	}
	return listFilesReadDir(searchDir)
}

// listFilesGit uses a single `git ls-files --cached --others --exclude-standard`
// invocation to list tracked and untracked-but-not-ignored files. When searchDir
// is not inside a git repository git exits non-zero and we return nil so the
// caller falls back to os.ReadDir.
func listFilesGit(searchDir, _ string) []FileSuggestion {
	cmd := exec.Command("git", "ls-files", "--cached", "--others", "--exclude-standard")
	cmd.Dir = searchDir
	out, err := cmd.Output()
	if err != nil {
		return nil
	}

	seen := make(map[string]bool)
	var results []FileSuggestion

	for line := range strings.SplitSeq(strings.TrimSpace(string(out)), "\n") {
		if line == "" {
			continue
		}
		// Normalize separators.
		line = filepath.ToSlash(line)
		addFileEntries(&results, seen, line, searchDir)
	}

	if len(results) == 0 {
		return nil
	}
	return results
}

// addFileEntries adds the file and any intermediate directory entries to
// results if not already seen. Paths are stored with forward slashes.
func addFileEntries(results *[]FileSuggestion, seen map[string]bool, relPath string, searchDir string) {
	// Add intermediate directories as suggestions (first component only).
	parts := strings.SplitN(relPath, "/", 2)
	if len(parts) > 1 {
		dir := parts[0] + "/"
		if !seen[dir] {
			seen[dir] = true
			*results = append(*results, FileSuggestion{RelPath: dir, IsDir: true})
		}
	}

	// Add the file itself.
	if !seen[relPath] {
		seen[relPath] = true
		*results = append(*results, FileSuggestion{RelPath: relPath, IsDir: false})
	}
}

// listFilesReadDir is the fallback when git is not available. Lists immediate
// children of dir via os.ReadDir, skipping hidden dirs and common noise.
func listFilesReadDir(dir string) []FileSuggestion {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}

	skip := map[string]bool{
		".git": true, "node_modules": true, ".kit": true,
		"__pycache__": true, ".venv": true, "vendor": true,
	}

	var results []FileSuggestion
	for _, e := range entries {
		name := e.Name()
		if skip[name] {
			continue
		}
		// Skip hidden files/dirs (except common config files).
		if strings.HasPrefix(name, ".") && name != ".env" && name != ".gitignore" {
			continue
		}
		if e.IsDir() {
			results = append(results, FileSuggestion{RelPath: name + "/", IsDir: true})
		} else {
			results = append(results, FileSuggestion{RelPath: name, IsDir: false})
		}
	}
	return results
}

// fuzzyFilterFiles scores and filters file suggestions against the query,
// returning the top maxFileSuggestions results sorted by score descending.
// Directories are boosted slightly so they appear near the top.
// files is treated as immutable; baseDir is prepended only to returned entries.
func fuzzyFilterFiles(files []FileSuggestion, baseDir, fullPrefix, query string) []FileSuggestion {
	if query == "" && fullPrefix == "" {
		// No filter — return a small copy (capped).
		n := min(len(files), maxFileSuggestions)
		out := make([]FileSuggestion, n)
		copy(out, files[:n])
		return out
	}

	// When there's a base dir but no query (e.g. "cmd/"), show everything
	// in that directory.
	if query == "" {
		out := make([]FileSuggestion, 0, min(len(files), maxFileSuggestions))
		for i := range files {
			if files[i].RelPath == "" {
				continue
			}
			entry := files[i]
			if baseDir != "" {
				entry.RelPath = baseDir + entry.RelPath
			}
			if !strings.HasPrefix(entry.RelPath, fullPrefix) || len(entry.RelPath) == len(fullPrefix) {
				continue
			}
			out = append(out, entry)
			if len(out) >= maxFileSuggestions {
				break
			}
		}
		return out
	}

	var scored []FileSuggestion
	queryLower := strings.ToLower(query)

	for i := range files {
		relPath := files[i].RelPath
		path := relPath
		if baseDir != "" {
			path = baseDir + relPath
		}

		score := scoreFilePath(queryLower, path)
		if score <= 0 {
			continue
		}

		// Boost directories so they appear near the top for navigation.
		if files[i].IsDir {
			score += 10
		}

		entry := files[i]
		entry.RelPath = path
		entry.Score = score
		scored = append(scored, entry)
	}

	// Sort by score descending.
	sort.Slice(scored, func(i, j int) bool {
		return scored[i].Score > scored[j].Score
	})

	if len(scored) > maxFileSuggestions {
		scored = scored[:maxFileSuggestions]
	}
	return scored
}

// scoreFilePath scores a file path against a fuzzy query. Higher is better.
// Returns 0 if there is no match.
func scoreFilePath(query, path string) int {
	pathLower := strings.ToLower(path)
	trimmedLower := strings.TrimSuffix(pathLower, "/")
	baseNameLower := trimmedLower
	if _, base, ok := strings.CutLast(trimmedLower, "/"); ok {
		baseNameLower = base
	}

	// Exact basename match.
	if baseNameLower == query {
		return 1000
	}

	// Basename starts with query.
	if strings.HasPrefix(baseNameLower, query) {
		return 800 - len(baseNameLower) + len(query)
	}

	// Basename contains query as substring.
	if strings.Contains(baseNameLower, query) {
		return 500 - len(baseNameLower) + len(query)
	}

	// Full path contains query as substring.
	if strings.Contains(pathLower, query) {
		return 300 - len(path) + len(query)
	}

	// Fuzzy character match on basename.
	if score := fuzzyCharacterMatch(query, baseNameLower); score > 0 {
		return score
	}

	// Fuzzy character match on full path.
	if score := fuzzyCharacterMatch(query, pathLower); score > 0 {
		return score - 50
	}

	return 0
}
