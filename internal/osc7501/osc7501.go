// Package osc7501 implements the Program Status Protocol (OSC 7501),
// revision 0.4: https://www.superlogical.com/rex/docs/build/program-status
//
// With this protocol a program tells its terminal what it does: it is idle, it
// works, it waits for the user, it is done, or it failed. Kit has the two
// roles. The TUI is a program: it sends reports (this file). The daemon is a
// terminal for the sessions that it hosts: it reads their reports
// (terminal.go).
//
// The specification is a draft. All that Kit knows about the format of a
// report is in this package, and the encoder is in this file only.
package osc7501

import (
	"encoding/base64"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// State is the value of the state key.
type State string

// The states of a record. StateClear is not a state: a report with it removes
// the record and each record below it. Without an ID it removes all records.
const (
	StateIdle    State = "idle"
	StateWorking State = "working"
	StateDone    State = "done"
	StateBlocked State = "blocked"
	StateError   State = "error"
	StateClear   State = "clear"
)

// Kind says what a blocked program waits for.
type Kind string

// The kinds of a blocked record.
const (
	// KindPermission: the user must approve an operation.
	KindPermission Kind = "permission"
	// KindQuestion: the user must give an answer.
	KindQuestion Kind = "question"
	// KindAuth: the user must give a login, a token or a password.
	KindAuth Kind = "auth"
)

// The limits of the protocol, in bytes.
const (
	// MaxSequenceBytes is the limit for one sequence, from OSC through ST.
	MaxSequenceBytes = 4096
	// MaxMsgBytes is the limit for the decoded text of msg.
	MaxMsgBytes = 2048
	// MaxTitleBytes is the limit for the decoded text of title.
	MaxTitleBytes = 192

	maxKeyBytes     = 16
	maxMsgEncoded   = 2732
	maxTitleEncoded = 256
	maxAppBytes     = 32
	maxIDBytes      = 128
	maxSegmentBytes = 32
	maxIDDepth      = 8
)

const (
	introducer = "\x1b]7501;"
	terminator = "\x1b\\"
)

// ClearAll is the report that removes all records from the terminal.
const ClearAll = introducer + "state=" + string(StateClear) + terminator

// Report is one program status report. A report replaces its record fully: a
// key that is absent from the report is absent from the record afterwards.
type Report struct {
	// State is necessary.
	State State
	// ID is the path of the record, for example "job/3". Empty is the root
	// record.
	ID string
	// Kind is sent only with StateBlocked.
	Kind Kind
	// App is the stable name of the program.
	App string
	// Title is a short label for the record.
	Title string
	// Msg is one line of text: what the record does, waits for, or completed.
	Msg string
}

// Encode returns the escape sequence for r. It returns "" for a report that
// the protocol does not permit: a state that is not known, or an ID that is
// not correct. The texts are made safe with CleanText before they are sent.
func Encode(r Report) string {
	return encode(r, -1, CleanText)
}

// asReceived is the text function for a record that a Tracker keeps. The
// parser accepted that text, so it goes out again unchanged.
func asReceived(s string, _ int) string { return s }

// encode is Encode with a progress value and a text function. A progress
// below zero is absent. text makes Title and Msg ready to send: CleanText for
// a new report, asReceived for a record that is sent again.
func encode(r Report, progress int, text func(s string, maxBytes int) string) string {
	if !validState(r.State) || (r.ID != "" && !ValidID(r.ID)) {
		return ""
	}
	var b strings.Builder
	b.WriteString(introducer)
	b.WriteString("state=")
	b.WriteString(string(r.State))
	pair := func(key, value string) {
		b.WriteByte(':')
		b.WriteString(key)
		b.WriteByte('=')
		b.WriteString(value)
	}
	if r.ID != "" {
		pair("id", r.ID)
	}
	if r.State != StateClear {
		if r.State == StateBlocked && validKind(r.Kind) {
			pair("kind", string(r.Kind))
		}
		if progress >= 0 && progress <= 100 && (r.State == StateWorking || r.State == StateBlocked) {
			pair("progress", strconv.Itoa(progress))
		}
		if validName(r.App, maxAppBytes) {
			pair("app", r.App)
		}
		if title := text(r.Title, MaxTitleBytes); title != "" {
			pair("title", base64.StdEncoding.EncodeToString([]byte(title)))
		}
		if msg := text(r.Msg, MaxMsgBytes); msg != "" {
			pair("msg", base64.StdEncoding.EncodeToString([]byte(msg)))
		}
	}
	b.WriteString(terminator)
	return b.String()
}

// CleanText makes s safe to send as msg or title. It replaces each control
// character and each byte that is not UTF-8 with a space, removes the space at
// the two ends, and cuts the result at maxBytes on a rune boundary.
func CleanText(s string, maxBytes int) string {
	s = strings.TrimSpace(strings.Map(func(r rune) rune {
		if r == utf8.RuneError || isControl(r) {
			return ' '
		}
		return r
	}, s))
	if len(s) <= maxBytes {
		return s
	}
	cut := maxBytes
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return strings.TrimSpace(s[:cut])
}

// DisplayText makes text from a report safe to show outside the terminal grid
// of its program. The text of a report is not trusted. DisplayText removes
// control characters, text direction overrides and other characters that
// change text and cannot be seen.
func DisplayText(s string) string {
	return strings.TrimSpace(strings.Map(func(r rune) rune {
		switch {
		case r == utf8.RuneError, isControl(r):
			return ' '
		case unicode.Is(unicode.Cf, r), unicode.Is(unicode.Zl, r), unicode.Is(unicode.Zp, r):
			return -1
		}
		return r
	}, s))
}

// Segment makes s into one segment of a record ID: at most 32 characters from
// the set that the protocol permits. A character from outside the set becomes
// "-". It returns "" if s is empty.
func Segment(s string) string {
	var b strings.Builder
	for i := 0; i < len(s) && b.Len() < maxSegmentBytes; i++ {
		if nameByte(s[i]) {
			b.WriteByte(s[i])
		} else {
			b.WriteByte('-')
		}
	}
	return b.String()
}

// ValidID reports whether id is a correct record ID: segments that "/" keeps
// apart, each of 1 to 32 permitted characters, no more than 8 levels and no
// more than 128 bytes.
func ValidID(id string) bool {
	if id == "" || len(id) > maxIDBytes {
		return false
	}
	depth := 0
	for segment := range strings.SplitSeq(id, "/") {
		depth++
		if depth > maxIDDepth || !validName(segment, maxSegmentBytes) {
			return false
		}
	}
	return true
}

// isControl reports whether r is a control character that the protocol does
// not permit in text: C0, DEL and C1.
func isControl(r rune) bool {
	return r <= 0x1f || (r >= 0x7f && r <= 0x9f)
}

func validState(s State) bool {
	switch s {
	case StateIdle, StateWorking, StateDone, StateBlocked, StateError, StateClear:
		return true
	}
	return false
}

func validKind(k Kind) bool {
	switch k {
	case KindPermission, KindQuestion, KindAuth:
		return true
	}
	return false
}

// validName reports whether s has 1 to maxBytes characters from the set of an
// app name and of an ID segment.
func validName(s string, maxBytes int) bool {
	if s == "" || len(s) > maxBytes {
		return false
	}
	for i := 0; i < len(s); i++ {
		if !nameByte(s[i]) {
			return false
		}
	}
	return true
}

func nameByte(c byte) bool {
	return (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') ||
		c == '_' || c == '.' || c == '+' || c == '-'
}
