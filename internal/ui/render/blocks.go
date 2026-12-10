// Package render provides pure rendering functions for message blocks.
// These functions are stateless and can be used by both streaming and
// historical message rendering paths, eliminating code duplication.
package render

import (
	"fmt"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/indaco/herald"

	"github.com/mark3labs/kit/internal/ui/fileutil"
	"github.com/mark3labs/kit/internal/ui/style"
)

// UserBlock-related rendering helpers and herald typography.

// HighlightFileTokens wraps @file tokens in the given text with the theme
// accent color so they stand out visually in rendered user messages.
func HighlightFileTokens(text string, theme style.Theme) string {
	accentStyle := style.GetCachedStyles().FileTokenAccent
	return fileutil.FileTokenPattern.ReplaceAllStringFunc(text, func(token string) string {
		return accentStyle.Render(token)
	})
}

// AssistantBlock renders an assistant message with markdown styling.
func AssistantBlock(content string, width int, theme style.Theme) string {
	if strings.TrimSpace(content) == "" {
		return ""
	}

	return AssistantBlockFromMarkdown(style.ToMarkdown(content, AssistantMarkdownWidth(width)), theme)
}

// AssistantMarkdownWidth is the width AssistantBlock renders markdown at for
// a block of the given full width.
func AssistantMarkdownWidth(width int) int {
	return width - style.ContentOffset - 1
}

// AssistantBlockFromMarkdown finishes an assistant block from markdown that
// was already rendered at AssistantMarkdownWidth(width), e.g. incrementally
// by a style.StreamingMarkdown. AssistantBlock(content, width, theme) equals
// AssistantBlockFromMarkdown(style.ToMarkdown(content, AssistantMarkdownWidth(width)), theme)
// for non-blank content.
func AssistantBlockFromMarkdown(markdown string, theme style.Theme) string {
	// Assistant prose carries no marker, so it is indented to the shared
	// content column rather than starting at the screen edge. Without this it
	// sits two columns left of every other block and the margin reads ragged.
	rendered := style.Indent(markdown, style.ContentOffset)
	return styleMarginBottom(theme, rendered)
}

// ReasoningBlock renders a reasoning/thinking block with muted italic text.
// If duration > 0, shows "Thought for Xs" label. Otherwise shows just "Thought".
// The width parameter is the full terminal width and controls soft-wrapping so
// long reasoning lines don't get cut off.
func ReasoningBlock(content string, duration int64, width int, ty *herald.Typography, theme style.Theme) string {
	renderedContent := ReasoningContent(content, width, ty)
	if renderedContent == "" {
		return ""
	}
	return ReasoningBlockFromContent(renderedContent, duration, theme)
}

// ReasoningContent renders just the styled content portion of a reasoning
// block (muted italic, soft-wrapped, indented to the shared content column)
// without the duration label. This is the expensive part of ReasoningBlock;
// callers that render repeatedly (e.g. a streaming item with a live duration
// counter) can cache this and compose it with ReasoningBlockFromContent per
// frame.
//
// width is the full terminal width; the content column is derived from it.
func ReasoningContent(content string, width int, ty *herald.Typography) string {
	if strings.TrimSpace(content) == "" {
		return ""
	}

	// Match live streaming styling: muted italic text.
	contentStr := trimReasoningContent(content)
	return renderReasoningSegment(contentStr, width, ty)
}

// Trim line endings as units so a CRLF never leaves a bare carriage return.
func trimReasoningContent(content string) string {
	for strings.HasSuffix(content, "\n") {
		content = strings.TrimSuffix(content[:len(content)-1], "\r")
	}
	for {
		content = strings.TrimLeft(content, " \t\n")
		rest, ok := strings.CutPrefix(content, "\r\n")
		if !ok {
			return content
		}
		content = rest
	}
}

func renderReasoningSegment(segment string, width int, ty *herald.Typography) string {
	if segment == "" {
		return ""
	}
	wrapped := wrapText(segment, style.ContentWidth(width))
	indented := style.Indent(wrapped, style.ContentOffset)
	return style.GetCachedStyles().Muted.Render(ty.Italic(indented))
}

// StreamingReasoning incrementally renders a growing reasoning trace so each
// streaming flush wraps and styles only newly completed lines plus the
// trailing incomplete line, avoiding O(N^2) work on long thinking traces.
type StreamingReasoning struct {
	prefix   string
	rendered string
	width    int
	themeGen uint64
}

// Reset clears any cached prefix.
func (s *StreamingReasoning) Reset() {
	*s = StreamingReasoning{}
}

// Render returns the styled reasoning content for content at width, reusing
// cached output for completed leading lines.
func (s *StreamingReasoning) Render(content string, width int, ty *herald.Typography) string {
	body := trimReasoningContent(content)
	if strings.TrimSpace(body) == "" {
		return ""
	}

	// An escape sequence can set a style that spans multiple lines.
	if strings.ContainsRune(body, '\x1b') {
		return renderReasoningSegment(body, width, ty)
	}

	themeGen := style.ThemeGeneration()
	if s.width != width || s.themeGen != themeGen || !strings.HasPrefix(body, s.prefix) {
		s.Reset()
		s.width = width
		s.themeGen = themeGen
	}

	if lastNL := strings.LastIndexByte(body, '\n'); lastNL >= len(s.prefix) {
		seg := strings.TrimSuffix(body[len(s.prefix):lastNL], "\r")
		segRendered := renderReasoningSegment(seg, width, ty)
		if s.prefix == "" {
			s.rendered = segRendered
		} else {
			s.rendered += "\n" + segRendered
		}
		s.prefix = body[:lastNL+1]
	}

	tail := body[len(s.prefix):]
	tailRendered := renderReasoningSegment(tail, width, ty)
	if s.prefix == "" {
		return tailRendered
	}
	return s.rendered + "\n" + tailRendered
}

// FormatReasoningDuration formats a reasoning duration in milliseconds for the
// "Thought for ..." label, or returns "" when duration <= 0.
func FormatReasoningDuration(duration int64) string {
	if duration <= 0 {
		return ""
	}
	if duration < 1000 {
		return fmt.Sprintf("%dms", duration)
	}
	return fmt.Sprintf("%.1fs", float64(duration)/1000)
}

// ReasoningBlockFromContent composes a pre-rendered reasoning content block
// (from ReasoningContent) with the duration label and bottom margin. This is
// cheap relative to ReasoningContent and safe to call per frame.
func ReasoningBlockFromContent(renderedContent string, duration int64, theme style.Theme) string {
	if renderedContent == "" {
		return ""
	}
	cs := style.GetCachedStyles()

	// Build label based on duration
	var label string
	if durationStr := FormatReasoningDuration(duration); durationStr != "" {
		label = cs.VeryMuted.Render("Thought for ") + cs.Accent.Render(durationStr)
	} else {
		label = cs.VeryMuted.Render("Thought")
	}
	// The label is part of the block, so it sits in the same column as the
	// content above it. Append the 1-line bottom gap directly instead of
	// running lipgloss MarginBottom over the entire rendered reasoning body.
	label = style.Indent(label, style.ContentOffset)

	return renderedContent + "\n" + label + "\n"
}

// AlertBody prepares content for a herald alert.
//
// herald prefixes every line of an alert with a two-column gutter bar but does
// not wrap: given a long line it emits a long line, which then wraps in the
// terminal emulator instead of in lipgloss. That corrupts the scroll list's
// height accounting, so alert content is wrapped to the content column first.
func AlertBody(content string, width int) string {
	return wrapText(content, style.ContentWidth(width))
}

// SystemBlock renders a system message with herald Note styling.
func SystemBlock(content string, width int, ty *herald.Typography, theme style.Theme) string {
	if strings.TrimSpace(content) == "" {
		content = "No content available"
	}

	rendered := ty.Note(AlertBody(content, width))
	return styleMarginBottom(theme, rendered)
}

// CustomBlock renders a message with herald Note styling and a custom label.
// Content is rendered as markdown before being wrapped in the alert.
func CustomBlock(content, label string, width int, theme style.Theme) string {
	if strings.TrimSpace(content) == "" {
		content = "No content available"
	}

	// Render markdown first, at the width the alert body will occupy.
	rendered := style.ToMarkdown(content, style.ContentWidth(width))

	ty := style.NewNoteTypography(label)
	return styleMarginBottom(theme, ty.Note(AlertBody(rendered, width)))
}

// ErrorBlock renders an error message with herald Caution styling.
func ErrorBlock(errorMsg string, width int, ty *herald.Typography, theme style.Theme) string {
	rendered := ty.Caution(AlertBody(errorMsg, width))
	return styleMarginBottom(theme, rendered)
}

// styleMarginBottom applies a 1-line margin bottom using the theme.
func styleMarginBottom(theme style.Theme, content string) string {
	return style.GetCachedStyles().MarginBottom1.Render(content)
}

// wrapText hard-wraps a string to the given width using lipgloss, which is
// ANSI-aware and preserves escape sequences across line breaks. Unlike word
// wrapping this also breaks runs with no spaces in them, which is what keeps a
// long path or a base64 blob inside the terminal.
func wrapText(s string, width int) string {
	return lipgloss.NewStyle().Width(width).Render(s)
}
