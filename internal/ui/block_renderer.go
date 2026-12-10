package ui

import (
	"image/color"
	"strings"
	"unicode/utf8"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/mark3labs/kit/internal/ui/style"
)

// blockRenderer handles rendering of content blocks with configurable options
type blockRenderer struct {
	align         *lipgloss.Position
	borderColor   *color.Color
	background    *color.Color
	foreground    *color.Color
	fullWidth     bool
	noBorder      bool
	paddingTop    int
	paddingBottom int
	paddingLeft   int
	paddingRight  int
	marginTop     int
	marginBottom  int
	width         int
}

// renderingOption configures block rendering
type renderingOption func(*blockRenderer)

// WithNoBorder returns a renderingOption that disables all borders on the
// block, rendering content with only padding.
func WithNoBorder() renderingOption {
	return func(c *blockRenderer) {
		c.noBorder = true
	}
}

// WithAlign returns a renderingOption that sets the horizontal alignment
// of the block content within its container. The align parameter accepts
// lipgloss.Left, lipgloss.Center, or lipgloss.Right positions.
func WithAlign(align lipgloss.Position) renderingOption {
	return func(c *blockRenderer) {
		c.align = &align
	}
}

// WithBorderColor returns a renderingOption that sets the border color
// for the block. The color parameter uses lipgloss.AdaptiveColor to support
// both light and dark terminal themes automatically.
func WithBorderColor(c color.Color) renderingOption {
	return func(br *blockRenderer) {
		br.borderColor = &c
	}
}

// WithBackground returns a renderingOption that sets a background color for
// the entire block, including the padded region.
func WithBackground(c color.Color) renderingOption {
	return func(r *blockRenderer) {
		r.background = &c
	}
}

// WithMarginBottom returns a renderingOption that sets the bottom margin
// for the block. The margin is specified in number of lines and adds
// vertical space below the block.
func WithMarginBottom(margin int) renderingOption {
	return func(c *blockRenderer) {
		c.marginBottom = margin
	}
}

// WithPaddingTop returns a renderingOption that sets the top padding
// for the block content. The padding is specified in number of lines
// and adds vertical space between the top border and the content.
func WithPaddingTop(padding int) renderingOption {
	return func(c *blockRenderer) {
		c.paddingTop = padding
	}
}

// WithPaddingBottom returns a renderingOption that sets the bottom padding
// for the block content. The padding is specified in number of lines
// and adds vertical space between the content and the bottom border.
func WithPaddingBottom(padding int) renderingOption {
	return func(c *blockRenderer) {
		c.paddingBottom = padding
	}
}

// renderContentBlock renders content with configurable styling options
func renderContentBlock(content string, containerWidth int, options ...renderingOption) string {
	renderer := &blockRenderer{
		fullWidth: true,
		// Blocks carry no interior vertical padding. Vertical rhythm in the
		// transcript comes from the single trailing gap every block appends
		// (style.BlockGap); padding inside the gutter as well opens a hole
		// above and below the text and makes the stripe look detached from
		// what it marks.
		paddingTop:    0,
		paddingBottom: 0,
		// The border glyph occupies column 0, so the padding that follows it
		// is one less than the shared content offset.
		paddingLeft:  style.ContentOffset - 1,
		paddingRight: style.RightMargin,
		width:        containerWidth,
	}

	for _, option := range options {
		option(renderer)
	}

	// Trailing blank lines inside the block would be drawn with the gutter
	// glyph beside them, which reads as an unfinished block rather than as
	// space. Command output usually ends with a newline, so this is the
	// common case, not the exceptional one. Vertical separation is the
	// margin's job.
	content = strings.TrimRight(content, "\n")

	// Resolve border configuration.
	hasBorder := !renderer.noBorder

	borderAlign := lipgloss.Left
	if renderer.align != nil {
		borderAlign = *renderer.align
	}

	var borderColor color.Color = lipgloss.NoColor{}
	if renderer.borderColor != nil {
		borderColor = *renderer.borderColor
	}

	theme := style.GetTheme()

	// Resolve foreground color: caller override or theme default.
	fgColor := theme.Text
	if renderer.foreground != nil {
		fgColor = *renderer.foreground
	}

	// Fast path: when content is left-aligned without a background color and
	// every line already fits inside the content column, assemble the block
	// directly without paying lipgloss's per-cell ANSI parse, wrap, and
	// grapheme-width passes.
	if renderer.background == nil && borderAlign != lipgloss.Right {
		if fast, ok := renderContentBlockFast(content, renderer, hasBorder, borderColor, fgColor); ok {
			return fast
		}
	}

	// Single-pass render: padding, border, and foreground in one style.
	blockStyle := lipgloss.NewStyle().
		PaddingLeft(renderer.paddingLeft).
		PaddingRight(renderer.paddingRight).
		PaddingTop(renderer.paddingTop).
		PaddingBottom(renderer.paddingBottom).
		Foreground(fgColor)

	if hasBorder {
		// One gutter glyph is used for every attributed block in the UI, so
		// the left edge reads as a single vocabulary rather than as several
		// competing border weights.
		blockStyle = blockStyle.BorderStyle(style.GutterBorder())

		switch borderAlign {
		case lipgloss.Right:
			blockStyle = blockStyle.
				BorderRight(true).
				BorderRightForeground(borderColor)
		default:
			blockStyle = blockStyle.
				BorderLeft(true).
				BorderLeftForeground(borderColor)
		}
	}

	if renderer.background != nil {
		blockStyle = blockStyle.Background(*renderer.background)
	}

	if renderer.fullWidth {
		// lipgloss v2 counts the border as part of Width. The full
		// container width leaves exactly widgetContentWidth columns for
		// the text, with or without the border.
		blockStyle = blockStyle.Width(renderer.width)
	}

	content = blockStyle.Render(content)

	// Add margins
	if renderer.marginTop > 0 {
		for range renderer.marginTop {
			content = "\n" + content
		}
	}
	if renderer.marginBottom > 0 {
		for range renderer.marginBottom {
			content = content + "\n"
		}
	}

	return content
}

// renderContentBlockFast lays out a left-aligned, background-free content block
// in a single pass over the lines, skipping lipgloss's ANSI parser and wrapper
// whenever every line fits inside the content width. Returns ("", false) when a
// line needs wrapping so the caller falls back to lipgloss.
func renderContentBlockFast(
	content string,
	r *blockRenderer,
	hasBorder bool,
	borderColor, fgColor color.Color,
) (string, bool) {
	borderCols := 0
	if hasBorder {
		borderCols = 1
	}
	contentBudget := r.width - borderCols - r.paddingLeft - r.paddingRight
	if !r.fullWidth || contentBudget <= 0 {
		return "", false
	}

	// Measure each line's visible width; bail out if any line exceeds the
	// content budget or contains a tab (whose expanded width depends on
	// column position).
	nLines := strings.Count(content, "\n") + 1
	var widthsStack [64]int
	var widths []int
	if nLines <= len(widthsStack) {
		widths = widthsStack[:0]
	} else {
		widths = make([]int, 0, nLines)
	}

	rest := content
	for {
		var line string
		nl := strings.IndexByte(rest, '\n')
		if nl >= 0 {
			line = rest[:nl]
			rest = rest[nl+1:]
		} else {
			line = rest
			rest = ""
		}
		w, ok := fastLineWidth(line)
		if !ok || w > contentBudget {
			return "", false
		}
		widths = append(widths, w)
		if nl < 0 {
			break
		}
	}

	// Build left prefix (optional styled gutter + left padding) and fg SGR
	// prefix/suffix for unstyled lines.
	var leftPrefix string
	if hasBorder {
		glyph := style.GutterGlyph
		if borderColor != nil {
			if _, noColor := borderColor.(lipgloss.NoColor); !noColor {
				glyph = lipgloss.NewStyle().Foreground(borderColor).Render(glyph)
			}
		}
		leftPrefix = glyph + strings.Repeat(" ", r.paddingLeft)
	} else if r.paddingLeft > 0 {
		leftPrefix = strings.Repeat(" ", r.paddingLeft)
	}

	fgOpen, fgClose := fgWrapSeqs(fgColor)
	totalInner := r.paddingLeft + contentBudget + r.paddingRight

	// Pre-allocate: original bytes + per-line prefix/padding/escapes + vertical chrome.
	var b strings.Builder
	b.Grow(len(content) + nLines*(len(leftPrefix)+len(fgOpen)+len(fgClose)+r.paddingRight+8) + r.marginTop + r.marginBottom + r.paddingTop + r.paddingBottom)

	for range r.marginTop {
		b.WriteByte('\n')
	}

	writeBlankRow := func() {
		if hasBorder {
			if borderColor != nil {
				if _, noColor := borderColor.(lipgloss.NoColor); !noColor {
					b.WriteString(leftPrefix[:len(leftPrefix)-r.paddingLeft])
				} else {
					b.WriteString(style.GutterGlyph)
				}
			} else {
				b.WriteString(style.GutterGlyph)
			}
		}
		writeSpaces(&b, totalInner)
	}

	for range r.paddingTop {
		writeBlankRow()
		b.WriteByte('\n')
	}

	rest = content
	for i := range nLines {
		if i > 0 {
			b.WriteByte('\n')
		}
		var line string
		if nl := strings.IndexByte(rest, '\n'); nl >= 0 {
			line = rest[:nl]
			rest = rest[nl+1:]
		} else {
			line = rest
			rest = ""
		}

		b.WriteString(leftPrefix)
		if line != "" {
			if fgOpen != "" {
				b.WriteString(fgOpen)
				b.WriteString(line)
				b.WriteString(fgClose)
			} else {
				b.WriteString(line)
			}
		}
		if pad := contentBudget - widths[i] + r.paddingRight; pad > 0 {
			writeSpaces(&b, pad)
		}
	}

	for range r.paddingBottom {
		b.WriteByte('\n')
		writeBlankRow()
	}
	for range r.marginBottom {
		b.WriteByte('\n')
	}

	return b.String(), true
}

// fastLineWidth computes the display width of a single line in a single byte
// scan. It handles printable ASCII, common 1-column UTF-8 block/box-drawing
// characters (U+2500..U+259F), and CSI SGR escape sequences without invoking
// the full UAX #29 grapheme iterator. Returns (0, false) if the line contains
// tabs, control characters, non-CSI escapes, or complex Unicode that needs the
// full ansi.StringWidth/lipgloss path.
func fastLineWidth(line string) (int, bool) {
	w := 0
	for i := 0; i < len(line); {
		c := line[i]
		if c >= 0x20 && c < 0x7f {
			w++
			i++
			continue
		}
		if c == 0x1b {
			// Only accept complete CSI sequences (\x1b[ params final).
			if i+1 >= len(line) || line[i+1] != '[' {
				return 0, false
			}
			j := i + 2
			for j < len(line) && line[j] >= 0x30 && line[j] <= 0x3f {
				j++
			}
			for j < len(line) && line[j] >= 0x20 && line[j] <= 0x2f {
				j++
			}
			if j >= len(line) || line[j] < 0x40 || line[j] > 0x7e {
				return 0, false
			}
			i = j + 1
			continue
		}
		if c < 0x20 || c == 0x7f {
			// Tabs, CR, or other control characters: defer to lipgloss.
			return 0, false
		}
		// Non-ASCII UTF-8: fast-path Box Drawing (U+2500..U+257F) and Block
		// Elements (U+2580..U+259F), which are all 3-byte UTF-8 and 1 column
		// wide (this covers half-block framebuffers and TUI chrome).
		if c == 0xe2 && i+2 < len(line) && line[i+1] >= 0x94 && line[i+1] <= 0x96 {
			// U+2500 = E2 94 80, U+259F = E2 96 9F
			if line[i+1] < 0x96 || line[i+2] <= 0x9f {
				w++
				i += 3
				continue
			}
		}
		// For any other UTF-8 (emoji, CJK, combining marks, etc.), fall back
		// to ansi.StringWidth on the remainder of the line.
		if !utf8.ValidString(line[i:]) {
			return 0, false
		}
		return w + ansi.StringWidth(line[i:]), true
	}
	return w, true
}

// fgWrapSeqs returns the SGR open and close sequences for fgColor, or ("", "")
// if fgColor is nil or NoColor.
func fgWrapSeqs(fgColor color.Color) (string, string) {
	if fgColor == nil {
		return "", ""
	}
	if _, noColor := fgColor.(lipgloss.NoColor); noColor {
		return "", ""
	}
	probe := lipgloss.NewStyle().Foreground(fgColor).Render("\x00")
	before, after, ok := strings.Cut(probe, "\x00")
	if !ok {
		return "", ""
	}
	return before, after
}

const spaceChunk = "                                                                "

func writeSpaces(b *strings.Builder, n int) {
	for n >= len(spaceChunk) {
		b.WriteString(spaceChunk)
		n -= len(spaceChunk)
	}
	if n > 0 {
		b.WriteString(spaceChunk[:n])
	}
}
