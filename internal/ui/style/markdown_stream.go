package style

import (
	"fmt"
	"strings"

	"charm.land/lipgloss/v2"
)

// StreamingMarkdown renders a markdown document that only ever grows at the
// end (a streaming LLM response) without re-rendering the whole document on
// every update.
//
// ToMarkdown is linear in the document length, and a streaming message is
// re-rendered on every flush, so over a long response the total work is
// quadratic: ~50ms per render at 60KB. StreamingMarkdown splits the document
// at stable block boundaries (see stableMarkdownBoundary), keeps the rendered
// output of everything before the last boundary, and renders only the tail.
//
// The split relies on herald joining top-level blocks with a blank line, so
// Render(content) equals ToMarkdown(content) for the boundaries chosen here.
// The boundary rule is conservative, but markdown has corner cases (e.g. a
// link reference definition in the tail that a link in the prefix uses), so
// callers should do one full ToMarkdown when the document is complete.
//
// The zero value is ready to use. Not safe for concurrent use.
type openFenceCache struct {
	lang     string
	char     byte
	fenceLen int
	source   string          // completed lines of the open fence (ends with '\n')
	hl       []string        // highlighted raw lines for source
	rendered strings.Builder // formatted + wrapped output for hl at numWidth
	numWidth int             // digit width used to format rendered
}

type StreamingMarkdown struct {
	// prefix is the source text rendered into rendered; it always ends at
	// a stable boundary. Empty when nothing is cached.
	prefix   string
	rendered string

	// fence caches incremental highlighting/wrapping while the uncached tail
	// is a single unclosed fenced code block. Stored behind a pointer so
	// StreamingMarkdown remains comparable with == (StreamingMarkdown{}).
	fence *openFenceCache

	width    int
	themeGen uint64
}

// Render returns the rendered markdown for content at width, reusing the
// cached prefix when content extends the previously rendered content.
func (s *StreamingMarkdown) Render(content string, width int) string {
	if s.width != width || s.themeGen != ThemeGeneration() || !strings.HasPrefix(content, s.prefix) {
		s.Reset()
		s.width = width
		s.themeGen = ThemeGeneration()
	}

	// Advance the cached prefix to the last stable boundary. Scanning resumes
	// at the old boundary: a boundary is always outside a code fence, so the
	// scan state there is known.
	if cut := stableMarkdownBoundary(content, len(s.prefix)); cut > len(s.prefix) {
		segment := ToMarkdown(content[len(s.prefix):cut], width)
		if s.rendered == "" {
			s.rendered = segment
		} else if segment != "" {
			s.rendered += "\n\n" + segment
		}
		s.prefix = content[:cut]
		s.resetFenceCache()
	}

	tail := content[len(s.prefix):]
	if strings.TrimSpace(tail) == "" {
		return s.rendered
	}

	var tailRendered string
	if out, ok := s.renderOpenFenceTail(tail, width); ok {
		tailRendered = out
	} else {
		s.resetFenceCache()
		tailRendered = ToMarkdown(tail, width)
	}
	switch {
	case s.rendered == "":
		return tailRendered
	case tailRendered == "":
		return s.rendered
	default:
		return s.rendered + "\n\n" + tailRendered
	}
}

func (s *StreamingMarkdown) resetFenceCache() {
	s.fence = nil
}

// renderOpenFenceTail incrementally renders tail when tail is a single
// unclosed fenced code block with at least 8 completed lines (enough that
// re-highlighting the full block every flush is expensive). It returns
// ("", false) for short blocks, closed fences, or any non-fence tail so
// those continue to go through ToMarkdown verbatim.
func (s *StreamingMarkdown) renderOpenFenceTail(tail string, width int) (string, bool) {
	before, after, ok := strings.Cut(tail, "\n")
	if !ok {
		return "", false
	}
	firstLine := strings.TrimRight(before, "\r")
	fc, fl := fenceOpen(firstLine)
	if fc == 0 {
		return "", false
	}

	// Extract info string (language name = first whitespace-delimited token).
	trimmed := strings.TrimLeft(firstLine, " ")
	info := strings.TrimSpace(trimmed[fl:])
	lang := info
	if sp := strings.IndexAny(info, " \t"); sp >= 0 {
		lang = info[:sp]
	}

	body := after
	// Bail out if the fence has closed anywhere in body, or if the block is
	// short enough that full ToMarkdown is already cheap and exact.
	lastNL := strings.LastIndexByte(body, '\n')
	if lastNL < 0 {
		return "", false
	}
	completed := body[:lastNL+1]
	if strings.Count(completed, "\n") < 8 {
		return "", false
	}
	// Check that no line in body closes the fence (including an un-terminated
	// final line that could already be a closing fence).
	if containsFenceClose(body, fc, fl) {
		return "", false
	}

	// Only activate for languages with a known lexer; unlabelled blocks are
	// already fast in herald-md without Chroma.
	if lang == "" {
		return "", false
	}

	// Reuse previously highlighted lines if completed extends s.fence.source.
	if s.fence == nil || s.fence.lang != lang || s.fence.char != fc || s.fence.fenceLen != fl || !strings.HasPrefix(completed, s.fence.source) {
		s.fence = &openFenceCache{
			lang:     lang,
			char:     fc,
			fenceLen: fl,
		}
	}
	f := s.fence

	// Highlight only the newly completed lines.
	oldCount := len(f.hl)
	if len(completed) > len(f.source) {
		delta := completed[len(f.source):]
		hlDelta := HighlightLang(delta, lang)
		deltaLines := strings.Split(hlDelta, "\n")
		// Preserve exact line count for trailing blank lines in delta.
		wantNew := strings.Count(delta, "\n")
		for len(deltaLines) < wantNew {
			deltaLines = append(deltaLines, "")
		}
		if len(deltaLines) > wantNew {
			deltaLines = deltaLines[:wantNew]
		}
		f.hl = append(f.hl, deltaLines...)
		f.source = completed
	}

	// Highlight the partial trailing line (if any).
	partial := body[lastNL+1:]
	var partialLine string
	hasPartial := partial != ""
	if hasPartial {
		partialLine = HighlightLang(partial, lang)
	}

	// Assemble with herald-style line numbers matching GetMarkdownTypography's
	// WithCodeLineNumbers(true). Format and wrap completed lines incrementally
	// in f.rendered; rebuild only when the line-number digit width grows
	// (e.g. 9 -> 10, 99 -> 100).
	totalLines := len(f.hl)
	if hasPartial {
		totalLines++
	}
	numWidth := digitWidth(totalLines)
	mutedOpen, mutedClose := mutedColorWrapSeqs()

	formatRow := func(lineNo int, text string) string {
		row := fmt.Sprintf("%s%*d %s %s", mutedOpen, numWidth, lineNo, mutedClose, text)
		if width > 0 && FastLineWidth(row) > width {
			return lipgloss.Wrap(row, width, "")
		}
		return row
	}

	if f.numWidth != numWidth {
		f.rendered.Reset()
		f.numWidth = numWidth
		oldCount = 0
	}
	for i := oldCount; i < len(f.hl); i++ {
		if f.rendered.Len() > 0 {
			f.rendered.WriteByte('\n')
		}
		f.rendered.WriteString(formatRow(i+1, f.hl[i]))
	}

	if !hasPartial {
		return f.rendered.String(), true
	}
	if f.rendered.Len() == 0 {
		return formatRow(totalLines, partialLine), true
	}
	return f.rendered.String() + "\n" + formatRow(totalLines, partialLine), true
}

func digitWidth(n int) int {
	w := 1
	for n >= 10 {
		n /= 10
		w++
	}
	return w
}

func mutedColorWrapSeqs() (string, string) {
	c := GetTheme().Markdown.Muted
	if c == nil {
		return "", ""
	}
	if _, noColor := c.(lipgloss.NoColor); noColor {
		return "", ""
	}
	probe := lipgloss.NewStyle().Foreground(c).Render("\x00")
	before, after, ok := strings.Cut(probe, "\x00")
	if !ok {
		return "", ""
	}
	return before, after
}

func containsFenceClose(body string, c byte, n int) bool {
	rest := body
	for len(rest) > 0 {
		var line string
		if nl := strings.IndexByte(rest, '\n'); nl >= 0 {
			line = strings.TrimRight(rest[:nl], "\r")
			rest = rest[nl+1:]
		} else {
			line = strings.TrimRight(rest, "\r")
			rest = ""
		}
		if isFenceClose(line, c, n) {
			return true
		}
	}
	return false
}

// Reset drops the cached prefix.
func (s *StreamingMarkdown) Reset() {
	*s = StreamingMarkdown{}
}

// stableMarkdownBoundary returns the byte offset of the last stable block
// boundary in content at or after from, or from if there is none. from must
// be 0 or a value previously returned by this function for a prefix of
// content.
//
// A stable boundary is the start of a line that:
//   - follows one or more blank lines,
//   - is outside a fenced code block,
//   - is not indented (so it cannot continue a list item or an indented
//     code block), and
//   - does not start a list item (so a loose list is never split in two).
//
// Everything before such a line is a sequence of complete top-level blocks
// that later text cannot change, and the text from it on renders as blocks
// of its own. The boundary line itself must also be complete (followed by a
// newline) so a marker that is still streaming in is not misread.
func stableMarkdownBoundary(content string, from int) int {
	best := from
	var fenceChar byte // '`' or '~' while inside a fence
	var fenceLen int
	prevBlank := false

	for pos := from; pos < len(content); {
		end := strings.IndexByte(content[pos:], '\n')
		if end < 0 {
			break // incomplete last line: never a boundary, never a fence
		}
		line := content[pos : pos+end]
		lineStart := pos
		pos += end + 1

		if fenceChar != 0 {
			if isFenceClose(line, fenceChar, fenceLen) {
				fenceChar = 0
			}
			prevBlank = false
			continue
		}
		if strings.TrimSpace(line) == "" {
			prevBlank = true
			continue
		}
		if prevBlank && lineStart > 0 && line[0] != ' ' && line[0] != '\t' && !isListItemStart(line) {
			best = lineStart
		}
		prevBlank = false
		if c, n := fenceOpen(line); c != 0 {
			fenceChar, fenceLen = c, n
		}
	}
	return best
}

// fenceOpen reports the fence character and length if line opens a fenced
// code block (up to three spaces of indent, then 3+ backticks or tildes).
func fenceOpen(line string) (byte, int) {
	trimmed := strings.TrimLeft(line, " ")
	if len(line)-len(trimmed) > 3 || len(trimmed) < 3 {
		return 0, 0
	}
	c := trimmed[0]
	if c != '`' && c != '~' {
		return 0, 0
	}
	n := 0
	for n < len(trimmed) && trimmed[n] == c {
		n++
	}
	if n < 3 {
		return 0, 0
	}
	// A backtick fence's info string may not contain backticks.
	if c == '`' && strings.IndexByte(trimmed[n:], '`') >= 0 {
		return 0, 0
	}
	return c, n
}

// isFenceClose reports whether line closes a fence opened with n chars c.
func isFenceClose(line string, c byte, n int) bool {
	trimmed := strings.TrimLeft(line, " ")
	if len(line)-len(trimmed) > 3 {
		return false
	}
	m := 0
	for m < len(trimmed) && trimmed[m] == c {
		m++
	}
	return m >= n && strings.TrimSpace(trimmed[m:]) == ""
}

// isListItemStart reports whether line starts with a bullet (-, *, +) or an
// ordered list marker (digits followed by . or )), followed by a space or
// the end of the line.
func isListItemStart(line string) bool {
	if line == "" {
		return false
	}
	markerEnd := 0
	switch line[0] {
	case '-', '*', '+':
		markerEnd = 1
	default:
		for markerEnd < len(line) && markerEnd < 9 && line[markerEnd] >= '0' && line[markerEnd] <= '9' {
			markerEnd++
		}
		if markerEnd == 0 || markerEnd >= len(line) || (line[markerEnd] != '.' && line[markerEnd] != ')') {
			return false
		}
		markerEnd++
	}
	return markerEnd == len(line) || line[markerEnd] == ' ' || line[markerEnd] == '\t'
}
