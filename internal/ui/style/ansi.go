package style

import (
	"image/color"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/charmbracelet/colorprofile"
	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/ansi/parser"
)

// This file makes raw terminal output safe to draw inside the TUI.
//
// A shell command that emits colour also emits everything else: cursor moves,
// erase-in-line, save/restore cursor, carriage returns for progress bars. A
// Bubble Tea viewport has no terminal underneath it that would honour those, so
// a program that repaints a progress bar corrupts the frame instead of updating
// one line. Two passes fix this:
//
//   - StripCursorControl removes the sequences that move the cursor or erase
//     the screen, and resolves carriage returns the way a terminal would.
//   - RemapANSI16 rewrites the 16 base SGR colours to explicit 24-bit values
//     taken from the active theme, so output does not inherit whatever the
//     user's terminal happens to use for "red" on this background.

// ---------------------------------------------------------------------------
// Palette
// ---------------------------------------------------------------------------

// ANSIPalette returns the 16 standard ANSI colours for a theme: indices 0-7 are
// the normal colours and 8-15 the bright ones.
//
// The palette is derived rather than configured. Command output is content the
// theme does not own, so the mapping reuses the theme slots that already carry
// the right meaning: Error is red, Success is green, Warning is amber, Info is
// blue, and so on. A theme that wants different raw-output colours would need
// sixteen more knobs in the theme file, which is a poor trade for output most
// users never look at closely.
//
// The result must be recomputed after a theme change, because it bakes in the
// colours resolved for the active background.
func ANSIPalette(t Theme) [16]color.Color {
	return [16]color.Color{
		// 0-7: normal.
		t.VeryMuted,
		t.Error,
		t.Success,
		t.Warning,
		t.Info,
		t.Accent,
		t.Secondary,
		t.Text,

		// 8-15: bright. Each is its normal counterpart moved away from the
		// background, which is what a terminal's "bright" variant is.
		ansibrighten(t.VeryMuted),
		ansibrighten(t.Error),
		ansibrighten(t.Success),
		ansibrighten(t.Warning),
		ansibrighten(t.Info),
		ansibrighten(t.Accent),
		ansibrighten(t.Secondary),
		ansibrighten(t.Text),
	}
}

// ansiBrightenMix is how far a bright ANSI slot is moved away from the plain
// one. A large move makes the two variants easy to tell apart at a glance,
// which is the whole point of a bright colour.
const ansiBrightenMix = 0.35

// ansibrighten moves c away from the reading extreme of the active background:
// toward white on a dark terminal, toward black on a light one.
//
// A nil colour returns nil, which leaves the terminal default in place. That is
// the right answer for a theme that does not define a slot.
func ansibrighten(c color.Color) color.Color {
	if c == nil {
		return nil
	}
	target := float64(255)
	if !isDarkBackground() {
		target = 0
	}
	r, g, b, _ := c.RGBA()
	mix := func(v uint32) uint8 {
		cur := float64(v >> 8)
		cur += (target - cur) * ansiBrightenMix
		if cur < 0 {
			cur = 0
		}
		if cur > 255 {
			cur = 255
		}
		return uint8(cur)
	}
	return color.RGBA{R: mix(r), G: mix(g), B: mix(b), A: 0xff}
}

// ---------------------------------------------------------------------------
// Cursor and screen control
// ---------------------------------------------------------------------------

// StripCursorControl removes the escape sequences that move the cursor, erase
// regions of the screen, or change terminal modes. Programs such as `git push`,
// `cargo build` and `npm install` emit all of them to animate progress bars.
// Replayed as text inside a viewport, those sequences corrupt the render state
// rather than animating anything.
//
// Preserved: SGR (colour and style) sequences, OSC hyperlinks, printable text.
// Stripped: CSI cursor movement, erase and scroll, save/restore cursor, DEC
// private mode set and reset, and the two-byte ESC save/restore sequences.
//
// Bare carriage returns are resolved too: the text after the last \r on a line
// replaces the text before it. This is what turns a progress bar that repaints
// itself into the single final state of that bar.
//
// This is not exactly what a real terminal shows. A terminal overwrites cell by
// cell, so `Downloading...\rDone` leaves `Doneding...` behind. Replacing the
// line instead keeps the transcript readable, which is the point of the
// transform. The one exception is a \r with nothing after it, which moves the
// cursor and writes nothing: there the text before it is kept, or a program that
// ends its line with a bare \r would lose that line entirely.
func StripCursorControl(s string) string {
	if !strings.ContainsRune(s, 0x1b) && !strings.ContainsRune(s, '\r') {
		return s
	}

	var buf strings.Builder
	buf.Grow(len(s))

	parser := ansi.GetParser()
	defer ansi.PutParser(parser)

	var state byte
	for len(s) > 0 {
		parser.Reset()
		seq, _, n, newState := ansi.DecodeSequence(s, state, parser)

		if ansi.HasCsiPrefix(seq) {
			switch parser.Command() & 0xff {
			case 'm':
				// SGR: colours and styles. Keep.
				buf.WriteString(seq)
			case 'h', 'l':
				// Mode set/reset. Never renders, so it is always safe to drop,
				// with or without the DEC private "?" prefix.
			case 'A', 'B', 'C', 'D', // cursor up, down, forward, back
				'E', 'F', // cursor next, previous line
				'G',      // cursor to column
				'H', 'f', // cursor position
				'J',      // erase display
				'K',      // erase line
				'S', 'T', // scroll up, down
				's', 'u': // save, restore cursor
				// Cursor and screen control. Drop.
			default:
				// Unknown. Keep it, so an unrecognised but harmless sequence
				// never turns into data loss.
				buf.WriteString(seq)
			}
		} else if ansi.HasEscPrefix(seq) && len(seq) == 2 {
			switch seq[1] {
			case '7', '8':
				// DEC save, restore cursor. Drop.
			default:
				buf.WriteString(seq)
			}
		} else {
			buf.WriteString(seq)
		}

		s = s[n:]
		state = newState
	}

	result := buf.String()
	if strings.ContainsRune(result, '\r') {
		result = resolveCarriageReturns(result)
	}
	return result
}

// resolveCarriageReturns keeps the text written after the last \r on each line.
// A \r with nothing after it is a cursor move with no write, so the text before
// it survives and the \r itself is dropped.
func resolveCarriageReturns(s string) string {
	lines := strings.Split(s, "\n")
	for i, line := range lines {
		idx := strings.LastIndexByte(line, '\r')
		if idx < 0 {
			continue
		}
		if idx == len(line)-1 {
			lines[i] = line[:idx]
			continue
		}
		lines[i] = line[idx+1:]
	}
	return strings.Join(lines, "\n")
}

// ---------------------------------------------------------------------------
// Colour remapping
// ---------------------------------------------------------------------------

// RemapANSI16 rewrites the basic 16-colour SGR codes in s to explicit 24-bit
// values from palette.
//
// Programs emit `\x1b[31m` and leave the choice of red to the terminal. Inside
// the TUI that default is chosen for ordinary terminal text, not for text drawn
// on this application's background, so it is often unreadable. Rewriting the
// code to truecolor keeps the output legible whatever the terminal is configured
// to do.
//
// Extended colours (`38`/`48`/`58` with `;5;n` or `;2;r;g;b`) and non-colour
// attributes (bold, italic, underline) pass through untouched, as do the default
// colour resets 39, 49 and 59.
func RemapANSI16(s string, palette [16]color.Color) string {
	if !strings.ContainsRune(s, 0x1b) {
		return s
	}

	var buf strings.Builder
	buf.Grow(len(s))

	parser := ansi.GetParser()
	defer ansi.PutParser(parser)

	var state byte
	for len(s) > 0 {
		parser.Reset()
		seq, _, n, newState := ansi.DecodeSequence(s, state, parser)

		if ansi.HasCsiPrefix(seq) && parser.Command() == 'm' {
			remapSGR(parser.Params(), palette, &buf)
		} else {
			buf.WriteString(seq)
		}

		s = s[n:]
		state = newState
	}

	return buf.String()
}

// remapSGR writes one SGR sequence back out, replacing 16-colour params with
// their truecolor equivalents from palette.
func remapSGR(params ansi.Params, palette [16]color.Color, buf *strings.Builder) {
	buf.WriteString("\x1b[")

	first := true
	// sep writes the parameter separator, unless this is the first parameter.
	sep := func() {
		if !first {
			buf.WriteByte(';')
		}
		first = false
	}

	for i := 0; i < len(params); i++ {
		p := params[i].Param(0)

		switch {
		// An extended-colour introducer swallows the params after it, so they
		// are copied whole. Reading them as separate attributes would corrupt
		// the sequence.
		case p == 38 || p == 48 || p == 58:
			sep()
			buf.WriteString(strconv.Itoa(p))
			i += copyExtendedColor(params, i, buf)

		case p >= 30 && p <= 37:
			sep()
			writeTruecolor(buf, 38, palette[p-30])
		case p >= 90 && p <= 97:
			sep()
			writeTruecolor(buf, 38, palette[8+p-90])
		case p >= 40 && p <= 47:
			sep()
			writeTruecolor(buf, 48, palette[p-40])
		case p >= 100 && p <= 107:
			sep()
			writeTruecolor(buf, 48, palette[8+p-100])

		default:
			sep()
			buf.WriteString(strconv.Itoa(p))
		}
	}

	buf.WriteByte('m')
}

// copyExtendedColor writes the tail of an extended-colour sequence — the `5;n`
// or `2;r;g;b` that follows an introducer — and returns how many params it
// consumed. The leading separator is written here because the caller has
// already written the introducer.
func copyExtendedColor(params ansi.Params, i int, buf *strings.Builder) int {
	if i+1 >= len(params) {
		return 0
	}
	sub := params[i+1].Param(0)
	buf.WriteByte(';')
	buf.WriteString(strconv.Itoa(sub))

	switch sub {
	case 5: // 256-colour: 38;5;n — one more param.
		if i+2 < len(params) {
			buf.WriteByte(';')
			buf.WriteString(strconv.Itoa(params[i+2].Param(0)))
			return 2
		}
		return 1
	case 2: // truecolour: 38;2;r;g;b — three more params.
		used := 1
		for j := 2; j <= 4 && i+j < len(params); j++ {
			buf.WriteByte(';')
			buf.WriteString(strconv.Itoa(params[i+j].Param(0)))
			used++
		}
		return used
	default:
		return 1
	}
}

// writeTruecolor appends `introducer;2;r;g;b` to buf. A nil colour emits only
// the introducer, which asks the terminal for its own default.
func writeTruecolor(buf *strings.Builder, introducer int, c color.Color) {
	buf.WriteString(strconv.Itoa(introducer))
	if c == nil {
		return
	}
	r, g, b, _ := c.RGBA()
	buf.WriteString(";2;")
	buf.WriteString(strconv.Itoa(int(r >> 8)))
	buf.WriteByte(';')
	buf.WriteString(strconv.Itoa(int(g >> 8)))
	buf.WriteByte(';')
	buf.WriteString(strconv.Itoa(int(b >> 8)))
}

// ---------------------------------------------------------------------------
// Full pipeline
// ---------------------------------------------------------------------------

// CompleteANSIOnly returns s with a trailing, unterminated escape sequence
// removed.
//
// Output arrives in whatever sized pieces the program chose to write, so a
// stream boundary can land in the middle of a colour code. Drawn as-is the
// partial code is printed literally for one frame — a flash of `[38;2;255;0`
// in the middle of the transcript — and then disappears when the rest arrives.
// Dropping the partial tail removes the flash at the cost of showing that one
// colour a frame late, which is invisible.
//
// This matters only while a command is still producing output. A finished
// buffer is complete by definition, so the scan finds a ground state at the end
// and returns s untouched.
func CompleteANSIOnly(s string) string {
	if !strings.ContainsRune(s, 0x1b) {
		return s
	}
	return cutAtGround(s)
}

// cutAtGround walks the escape sequences and returns everything up to the last
// one that ends with the parser back in its ground state.
func cutAtGround(s string) string {
	p := ansi.GetParser()
	defer ansi.PutParser(p)

	var state byte
	rest := s
	cut := 0

	for len(rest) > 0 {
		p.Reset()
		_, _, n, newState := ansi.DecodeSequence(rest, state, p)
		if n == 0 {
			break
		}
		rest = rest[n:]
		state = newState
		if state == parser.GroundState {
			cut = len(s) - len(rest)
		}
	}

	return s[:cut]
}

// CompleteANSIFrom returns s with a leading fragment of an escape sequence
// removed.
//
// It is the counterpart of CompleteANSIOnly for the other end of a window. A
// block that shows only the tail of a very long line cuts at an arbitrary byte,
// and that byte can be the middle of a colour code; the half before the cut
// would otherwise be printed literally.
//
// A fragment is recognised by its shape, because the caller cannot say whether
// the window starts mid-sequence: an optional introducer, then parameter bytes,
// then a final byte. Text that does not have that shape is returned unchanged,
// so ordinary content is never eaten. A string that begins with ESC is left
// alone; that is a sequence that starts cleanly, and CompleteANSIOnly is the
// function that judges it.
func CompleteANSIFrom(s string) string {
	if s == "" || s[0] == 0x1b {
		return s
	}

	i := 0
	if isSequenceIntroducer(s[0]) {
		i++
	}
	for i < len(s) && isSequenceParam(s[i]) {
		i++
	}
	// A single leading character is ordinary text. A fragment always carries at
	// least the introducer or one parameter before its final byte.
	if i > 0 && i < len(s) && isSequenceFinal(s[i]) {
		return s[i+1:]
	}
	return s
}

// isSequenceIntroducer reports whether b opens an escape sequence body.
func isSequenceIntroducer(b byte) bool {
	switch b {
	case '[', ']', 'P', '^', '_', '(', ')':
		return true
	}
	return false
}

// isSequenceParam reports whether b is one of the parameter bytes 0x30-0x3F.
func isSequenceParam(b byte) bool { return b >= 0x30 && b <= 0x3f }

// isSequenceFinal reports whether b is one of the final bytes 0x40-0x7E, which
// is what terminates a CSI, OSC or other escape sequence.
func isSequenceFinal(b byte) bool { return b >= 0x40 && b <= 0x7e }

// NormalizeOutput prepares raw shell output for drawing in the scrollback. It is
// the whole pipeline in one call: CompleteANSIOnly, StripCursorControl,
// RemapANSI16, and a downsample to whatever colour depth the terminal can
// actually show.
//
// The order matters. Cursor control has to go first, because a removed
// `\x1b[K` can unbalance the style state that the remap then rewrites. The
// downsample has to go last, so it sees the final truecolor values.
//
// All three ANSI steps run in a single byte scan over s, avoiding the cost of
// three separate decode loops and intermediate string allocations.
func NormalizeOutput(s string) string {
	if s == "" {
		return s
	}
	hasEsc := strings.IndexByte(s, 0x1b) >= 0
	hasCR := strings.IndexByte(s, '\r') >= 0
	if !hasEsc && !hasCR {
		return s
	}

	if hasEsc {
		s = normalizeANSI(s, ANSIPalette(GetTheme()), hasCR)
	} else {
		s = resolveCarriageReturns(s)
	}

	// Below truecolor the 24-bit codes the remap just wrote are not all
	// displayable. colorprofile.Writer picks the nearest colour the terminal
	// has, and drops colour entirely when the terminal has none.
	if p := terminalColorProfile(); p < colorprofile.TrueColor {
		var b strings.Builder
		w := &colorprofile.Writer{Forward: &b, Profile: p}
		if _, err := w.WriteString(s); err == nil {
			return b.String()
		}
	}
	return s
}

// precomputedPalette holds the preformatted ";2;R;G;B" suffixes (or empty for
// nil slots) for each of the 16 ANSI colours so remapSGR never calls
// c.RGBA() or strconv.Itoa per escape sequence.
type precomputedPalette struct {
	fg [16]string
	bg [16]string
}

func buildPrecomputedPalette(palette [16]color.Color) precomputedPalette {
	var p precomputedPalette
	var buf [32]byte
	for i, c := range palette {
		if c == nil {
			p.fg[i] = "38"
			p.bg[i] = "48"
			continue
		}
		r, g, b, _ := c.RGBA()
		tmp := buf[:0]
		tmp = append(tmp, "38;2;"...)
		tmp = strconv.AppendInt(tmp, int64(r>>8), 10)
		tmp = append(tmp, ';')
		tmp = strconv.AppendInt(tmp, int64(g>>8), 10)
		tmp = append(tmp, ';')
		tmp = strconv.AppendInt(tmp, int64(b>>8), 10)
		p.fg[i] = string(tmp)

		tmp = buf[:0]
		tmp = append(tmp, "48;2;"...)
		tmp = strconv.AppendInt(tmp, int64(r>>8), 10)
		tmp = append(tmp, ';')
		tmp = strconv.AppendInt(tmp, int64(g>>8), 10)
		tmp = append(tmp, ';')
		tmp = strconv.AppendInt(tmp, int64(b>>8), 10)
		p.bg[i] = string(tmp)
	}
	return p
}

// normalizeANSI combines CompleteANSIOnly, StripCursorControl, and RemapANSI16
// into a single linear scan over s. Plain text runs between escape sequences
// are bulk-copied with strings.IndexByte, and complete CSI sequences are parsed
// directly without invoking ansi.DecodeSequence per byte. Non-CSI sequences
// (OSC, DCS, ESC) delegate to ansi.DecodeSequence for full spec fidelity.
func normalizeANSI(s string, palette [16]color.Color, hasCR bool) string {
	pp := buildPrecomputedPalette(palette)

	var buf strings.Builder
	buf.Grow(len(s) + len(s)/4)

	var p *ansi.Parser
	defer func() {
		if p != nil {
			ansi.PutParser(p)
		}
	}()

	i := 0
	n := len(s)
	for i < n {
		// Bulk-copy everything up to the next ESC byte.
		esc := strings.IndexByte(s[i:], 0x1b)
		if esc < 0 {
			buf.WriteString(s[i:])
			break
		}
		if esc > 0 {
			buf.WriteString(s[i : i+esc])
			i += esc
		}

		// Trailing bare ESC is an incomplete sequence: drop it.
		if i+1 >= n {
			break
		}

		next := s[i+1]
		if next == '[' {
			// CSI sequence: ESC '[' <param 0x30-0x3F>* <interm 0x20-0x2F>* <final 0x40-0x7E>
			j := i + 2
			paramStart := j
			for j < n && s[j] >= 0x30 && s[j] <= 0x3f {
				j++
			}
			paramEnd := j
			intermStart := j
			for j < n && s[j] >= 0x20 && s[j] <= 0x2f {
				j++
			}
			if j >= n {
				// Unterminated CSI at end of buffer: drop it (CompleteANSIOnly).
				break
			}
			final := s[j]
			if final >= 0x40 && final <= 0x7e {
				seqEnd := j + 1
				switch final {
				case 'm':
					if intermStart == j {
						writeRemappedSGR(&buf, s[i:seqEnd], s[paramStart:paramEnd], &pp)
					} else {
						buf.WriteString(s[i:seqEnd])
					}
				case 'h', 'l',
					'A', 'B', 'C', 'D',
					'E', 'F',
					'G',
					'H', 'f',
					'J',
					'K',
					'S', 'T',
					's', 'u':
					// Cursor/screen/mode control: drop.
				default:
					buf.WriteString(s[i:seqEnd])
				}
				i = seqEnd
				continue
			}
			// Malformed CSI (e.g. embedded ESC or control byte): fall through
			// to the spec parser so behaviour matches DecodeSequence.
		}

		// Fast path for 2-byte ESC save/restore cursor (\x1b7, \x1b8).
		if next == '7' || next == '8' {
			i += 2
			continue
		}

		// General escape sequence (OSC, DCS, APC, 2-byte ESC, etc.): use the
		// full ANSI state machine so termination and state transitions match
		// CompleteANSIOnly + StripCursorControl + RemapANSI16.
		if p == nil {
			p = ansi.GetParser()
		}
		p.Reset()
		seq, _, consumed, newState := ansi.DecodeSequence(s[i:], parser.GroundState, p)
		if consumed == 0 {
			break
		}
		if newState != parser.GroundState {
			// Unterminated sequence at end of buffer: drop it.
			break
		}
		buf.WriteString(seq)
		i += consumed
	}

	result := buf.String()
	if hasCR && strings.IndexByte(result, '\r') >= 0 {
		result = resolveCarriageReturns(result)
	}
	return result
}

// writeRemappedSGR writes an SGR sequence to buf, remapping any 16-colour
// parameter (30-37, 40-47, 90-97, 100-107) using pp. When the sequence
// contains no 16-colour codes (e.g. `\x1b[0m`, `\x1b[1m`, `\x1b[38;2;...m`),
// raw is copied verbatim with zero parsing overhead.
func writeRemappedSGR(buf *strings.Builder, raw, params string, pp *precomputedPalette) {
	// Fast check: empty params (\x1b[m) or common reset (\x1b[0m) need no remap.
	if len(params) == 0 || params == "0" || params == "1" || params == "39" || params == "49" {
		buf.WriteString(raw)
		return
	}

	// Parse semicolon-separated decimal params into a small stack buffer.
	// If any non-digit/non-semicolon (e.g. colon sub-params like 38:2:r:g:b
	// or private prefix) appears, copy raw verbatim to match RemapANSI16.
	var vals [16]int
	nVals := 0
	needsRemap := false

	cur := 0
	for k := 0; k <= len(params); k++ {
		if k == len(params) || params[k] == ';' {
			if nVals >= len(vals) {
				// Fall back to raw copy if an extraordinarily long SGR appears.
				writeRemappedSGRSlow(buf, params, pp)
				return
			}
			vals[nVals] = cur
			nVals++
			cur = 0
			continue
		}
		c := params[k]
		if c < '0' || c > '9' {
			// Non-standard SGR (private marker or colon sub-params): pass through.
			buf.WriteString(raw)
			return
		}
		cur = cur*10 + int(c-'0')
	}

	// Check if any parameter is a remappable 16-colour code (skipping extended
	// colour payloads 38/48/58).
	for k := 0; k < nVals; k++ {
		v := vals[k]
		if v == 38 || v == 48 || v == 58 {
			if k+1 < nVals {
				switch vals[k+1] {
				case 5:
					k += 2
				case 2:
					k += 4
				default:
					k++
				}
			}
			continue
		}
		if (v >= 30 && v <= 37) || (v >= 40 && v <= 47) || (v >= 90 && v <= 97) || (v >= 100 && v <= 107) {
			needsRemap = true
			break
		}
	}

	if !needsRemap {
		buf.WriteString(raw)
		return
	}

	buf.WriteString("\x1b[")
	var numBuf [16]byte
	for k := 0; k < nVals; k++ {
		if k > 0 {
			buf.WriteByte(';')
		}
		v := vals[k]
		switch {
		case v == 38 || v == 48 || v == 58:
			buf.Write(strconv.AppendInt(numBuf[:0], int64(v), 10))
			if k+1 < nVals {
				sub := vals[k+1]
				buf.WriteByte(';')
				buf.Write(strconv.AppendInt(numBuf[:0], int64(sub), 10))
				switch sub {
				case 5:
					if k+2 < nVals {
						buf.WriteByte(';')
						buf.Write(strconv.AppendInt(numBuf[:0], int64(vals[k+2]), 10))
						k += 2
					} else {
						k++
					}
				case 2:
					used := 1
					for j := 2; j <= 4 && k+j < nVals; j++ {
						buf.WriteByte(';')
						buf.Write(strconv.AppendInt(numBuf[:0], int64(vals[k+j]), 10))
						used++
					}
					k += used
				default:
					k++
				}
			}
		case v >= 30 && v <= 37:
			buf.WriteString(pp.fg[v-30])
		case v >= 90 && v <= 97:
			buf.WriteString(pp.fg[8+v-90])
		case v >= 40 && v <= 47:
			buf.WriteString(pp.bg[v-40])
		case v >= 100 && v <= 107:
			buf.WriteString(pp.bg[8+v-100])
		default:
			buf.Write(strconv.AppendInt(numBuf[:0], int64(v), 10))
		}
	}
	buf.WriteByte('m')
}

func writeRemappedSGRSlow(buf *strings.Builder, params string, pp *precomputedPalette) {
	parts := strings.Split(params, ";")
	vals := make([]int, len(parts))
	for i, part := range parts {
		v := 0
		for j := range len(part) {
			v = v*10 + int(part[j]-'0')
		}
		vals[i] = v
	}
	buf.WriteString("\x1b[")
	var numBuf [16]byte
	for k := 0; k < len(vals); k++ {
		if k > 0 {
			buf.WriteByte(';')
		}
		v := vals[k]
		switch {
		case v == 38 || v == 48 || v == 58:
			buf.Write(strconv.AppendInt(numBuf[:0], int64(v), 10))
			if k+1 < len(vals) {
				sub := vals[k+1]
				buf.WriteByte(';')
				buf.Write(strconv.AppendInt(numBuf[:0], int64(sub), 10))
				switch sub {
				case 5:
					if k+2 < len(vals) {
						buf.WriteByte(';')
						buf.Write(strconv.AppendInt(numBuf[:0], int64(vals[k+2]), 10))
						k += 2
					} else {
						k++
					}
				case 2:
					used := 1
					for j := 2; j <= 4 && k+j < len(vals); j++ {
						buf.WriteByte(';')
						buf.Write(strconv.AppendInt(numBuf[:0], int64(vals[k+j]), 10))
						used++
					}
					k += used
				default:
					k++
				}
			}
		case v >= 30 && v <= 37:
			buf.WriteString(pp.fg[v-30])
		case v >= 90 && v <= 97:
			buf.WriteString(pp.fg[8+v-90])
		case v >= 40 && v <= 47:
			buf.WriteString(pp.bg[v-40])
		case v >= 100 && v <= 107:
			buf.WriteString(pp.bg[8+v-100])
		default:
			buf.Write(strconv.AppendInt(numBuf[:0], int64(v), 10))
		}
	}
	buf.WriteByte('m')
}

// StripForContext returns s with every escape sequence removed. This is the
// form that goes to the language model: the model reads text, and escape
// sequences are noise it can only misread.
func StripForContext(s string) string {
	return ansi.Strip(s)
}

// ---------------------------------------------------------------------------
// Cleanup helpers
// ---------------------------------------------------------------------------

// TrimTrailingResets removes trailing whitespace and the bare reset sequences
// that programs append after their last line of output.
//
// The reset sits between the content and the newline, so trimming only "\n"
// misses it: `\x1b[0m\n` is what `task` and several other tools emit, and the
// bytes in between are exactly what the loop below walks back over.
func TrimTrailingResets(s string) string {
	for {
		trimmed := strings.TrimRight(s, " \t\r\n")
		trimmed = strings.TrimSuffix(trimmed, "\x1b[0m")
		if trimmed == s {
			return s
		}
		s = trimmed
	}
}

// FirstLines returns the first count lines of s, or all of s when it has fewer.
func FirstLines(s string, count int) string {
	if count <= 0 {
		return ""
	}
	end := 0
	for i := range count {
		next := strings.IndexByte(s[end:], '\n')
		if next < 0 {
			return s
		}
		end += next
		if i == count-1 {
			return s[:end]
		}
		end++
	}
	return s
}

// FastLineWidth computes the display width of a single line (no newlines) in a
// single byte scan, handling printable ASCII, CSI escape sequences, and
// U+2500..U+259F box/block characters without invoking the UAX #29 grapheme
// iterator. Falls back to ansi.StringWidth for other UTF-8 or non-CSI escapes.
func FastLineWidth(line string) int {
	w, ok := FastLineWidthStrict(line)
	if ok {
		return w
	}
	return ansi.StringWidth(line)
}

// FastLineWidthStrict computes the display width of a single line in one byte
// scan. Returns (0, false) if the line contains tabs, control characters,
// non-CSI escapes, or invalid UTF-8 so callers that need exact lipgloss
// behaviour can fall back.
func FastLineWidthStrict(line string) (int, bool) {
	w := 0
	for i := 0; i < len(line); {
		c := line[i]
		if c >= 0x20 && c < 0x7f {
			w++
			i++
			continue
		}
		if c == 0x1b {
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
			return 0, false
		}
		// Box Drawing (U+2500..U+257F) and Block Elements (U+2580..U+259F)
		// are 3-byte UTF-8 and 1 column wide.
		if c == 0xe2 && i+2 < len(line) && line[i+1] >= 0x94 && line[i+1] <= 0x96 {
			if line[i+1] < 0x96 || line[i+2] <= 0x9f {
				w++
				i += 3
				continue
			}
		}
		if !utf8.ValidString(line[i:]) {
			return 0, false
		}
		return w + ansi.StringWidth(line[i:]), true
	}
	return w, true
}

// FastBlockWidth returns the maximum display width across all lines of s.
func FastBlockWidth(s string) int {
	maxW := 0
	rest := s
	for {
		var line string
		nl := strings.IndexByte(rest, '\n')
		if nl >= 0 {
			line = rest[:nl]
			rest = rest[nl+1:]
		} else {
			line = rest
		}
		if w := FastLineWidth(line); w > maxW {
			maxW = w
		}
		if nl < 0 {
			break
		}
	}
	return maxW
}
