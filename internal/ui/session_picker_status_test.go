package ui

import (
	"strings"
	"testing"
	"time"

	"charm.land/lipgloss/v2"

	"github.com/mark3labs/kit/internal/osc7501"
)

// Tests for the program status (OSC 7501) in the session picker.

func TestSessionStatusText(t *testing.T) {
	tests := []struct {
		name  string
		entry SessionEntry
		want  string
	}{
		{"a session that reported nothing", SessionEntry{}, ""},
		{"an idle session has no mark", SessionEntry{State: osc7501.StateIdle, Message: "ready"}, ""},
		{"a state that is not known has no mark", SessionEntry{State: "sleeping", Message: "zzz"}, ""},
		{"working with the tool name", SessionEntry{State: osc7501.StateWorking, Message: "bash"}, "◐ working: bash"},
		{"working with no text", SessionEntry{State: osc7501.StateWorking}, "◐ working"},
		{"blocked with text", SessionEntry{State: osc7501.StateBlocked, Kind: osc7501.KindPermission, Message: "Approval needed"},
			"▲ blocked: Approval needed"},
		{"blocked with no text shows the kind", SessionEntry{State: osc7501.StateBlocked, Kind: osc7501.KindAuth}, "▲ blocked: auth"},
		{"done", SessionEntry{State: osc7501.StateDone}, "✓ done"},
		{"error with text", SessionEntry{State: osc7501.StateError, Message: "rate limit"}, "✗ error: rate limit"},
		// The text comes from the program in the session. It cannot colour
		// the row, start a new line or turn the text round.
		{"text that is not trusted", SessionEntry{State: osc7501.StateError, Message: "\x1b[31mred\u202etxt.exe\nnext\u200b  line"},
			"✗ error: [31mredtxt.exe next line"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := sessionStatus(tt.entry); got != tt.want {
				t.Errorf("sessionStatus() = %q, want %q", got, tt.want)
			}
		})
	}
}

// pickerLines renders the picker and returns its lines as plain text.
func pickerLines(m *sessionPickerModel) []string {
	return strings.Split(stripAnsi(m.View().Content), "\n")
}

// lineWith returns the first line that contains want, or "".
func lineWith(lines []string, want string) string {
	for _, line := range lines {
		if strings.Contains(line, want) {
			return line
		}
	}
	return ""
}

func TestSessionPickerShowsTheProgramStatus(t *testing.T) {
	m := newSessionPickerModel([]SessionEntry{
		{ID: 1, Name: "quiet", Started: time.Now(), State: osc7501.StateIdle},
		{ID: 2, Name: "asks", Started: time.Now(), State: osc7501.StateBlocked, Kind: osc7501.KindPermission, Message: "Approval needed"},
		{ID: 3, Name: "builds", Started: time.Now(), State: osc7501.StateWorking, Message: "bash"},
		{ID: 4, Name: "old", Started: time.Now()},
	}, "Live sessions")
	m.width, m.height = 100, 40

	lines := pickerLines(m)
	if line := lineWith(lines, "asks"); !strings.Contains(line, "▲ blocked: Approval needed") {
		t.Errorf("the row of the blocked session is %q", line)
	}
	if line := lineWith(lines, "builds"); !strings.Contains(line, "◐ working: bash") {
		t.Errorf("the row of the working session is %q", line)
	}
	for _, name := range []string{"quiet", "old"} {
		line := lineWith(lines, name)
		if line == "" {
			t.Fatalf("no row for the session %q", name)
		}
		for _, mark := range []string{"◐", "▲", "✓", "✗"} {
			if strings.Contains(line, mark) {
				t.Errorf("the row of the session %q has a mark: %q", name, line)
			}
		}
	}

	// The search line finds the sessions that wait for the user.
	for _, ch := range "blocked" {
		pressKey(t, m, string(ch))
	}
	var found []string
	for _, item := range m.popup.Items() {
		if row := item.Meta.(pickerRow); row.selectable && !row.isNew {
			found = append(found, row.entry.Name)
		}
	}
	if len(found) != 1 || found[0] != "asks" {
		t.Errorf("the search for \"blocked\" found %v, want [asks]", found)
	}
}

// The text of a session is not trusted, and it can be long. It does not get
// to the terminal as an escape sequence, and it does not push the name of the
// session out of the row. A row that is narrow keeps the mark.
func TestSessionPickerStatusTextIsSafeAndShort(t *testing.T) {
	evil := "\x1b]0;new title\x07\x1b[2J" + strings.Repeat("long text ", 40)
	wantStatus := map[int]string{120: "✗ error: ]0;new title", 80: "✗ error: ]0;", 50: "✗ · "}
	for _, width := range []int{120, 80, 50} {
		m := newSessionPickerModel([]SessionEntry{
			{ID: 7, Name: "session-name", Started: time.Now(), State: osc7501.StateError, Message: evil},
		}, "Live sessions")
		m.width, m.height = width, 24

		frame := m.View().Content
		if strings.Contains(frame, "\x1b]0;") || strings.Contains(frame, "\x1b[2J") {
			t.Errorf("width %d: an escape sequence of the session is in the frame", width)
		}
		row := lineWith(strings.Split(frame, "\n"), "✗")
		if !strings.Contains(stripAnsi(row), wantStatus[width]) {
			t.Fatalf("width %d: the row has no %q:\n%s", width, wantStatus[width], stripAnsi(frame))
		}
		// The narrowest row has no room for the number after the name.
		wantName := "session-name (7)"
		if width == 50 {
			wantName = "session-name"
		}
		if !strings.Contains(stripAnsi(row), wantName) {
			t.Errorf("width %d: the status pushed the name out: %q", width, stripAnsi(row))
		}
		// The box of the picker has the same width on each line: a row
		// that is too long would push its border out.
		for line := range strings.SplitSeq(frame, "\n") {
			if lipgloss.Width(line) != lipgloss.Width(row) {
				t.Fatalf("width %d: the lines have different widths:\n%s", width, stripAnsi(frame))
			}
		}
	}
}

// The name of a session and its directory can have wide characters: one
// character, two columns. The row gives columns to the status, so the name
// must be cut by columns and not by characters. If not, the row is wider
// than the list.
func TestSessionPickerRowWithWideTextFitsItsWidth(t *testing.T) {
	m := newSessionPickerModel(nil, "Live sessions")
	wide := strings.Repeat("界", 10)
	entries := []SessionEntry{
		// A long right part in a narrow row: the name gets what is left,
		// and not ten columns that the row does not have.
		{ID: 12, Name: "session-name", Clients: 2, Started: time.Now().Add(-3 * time.Hour), State: osc7501.StateWorking},
		{ID: 12, Name: wide, Clients: 2, Started: time.Now().Add(-3 * time.Hour), State: osc7501.StateBlocked, Kind: osc7501.KindAuth},
		{ID: 12, Name: wide, State: osc7501.StateWorking},
		{ID: 12, Name: wide, State: osc7501.StateBlocked, Kind: osc7501.KindPermission, Message: "Approval needed"},
		{ID: 12, Name: wide, Cwd: "/srv/" + wide + "/" + wide, Clients: 2, State: osc7501.StateError, Message: wide},
		{ID: 12, Name: wide, Cwd: "/srv/" + wide},
	}
	// The parts of a row that have a fixed width (the mark, the number of
	// clients, the age) need this many columns. A list that is narrower
	// cuts the row, and the mark can then be out of view.
	const fixedParts = 26
	for i, e := range entries {
		for width := 10; width <= 90; width++ {
			for _, cursor := range []bool{false, true} {
				row := stripAnsi(m.renderRow(PopupItem{Meta: pickerRow{entry: e, selectable: true}}, width, cursor))
				if got := lipgloss.Width(row); got > width {
					t.Errorf("entry %d, width %d, cursor %v: the row has %d columns: %q", i, width, cursor, got, row)
				}
				if mark := sessionStatusMark(e.State); width >= fixedParts && !strings.Contains(row, mark) {
					t.Errorf("entry %d, width %d: the row has no mark %q: %q", i, width, mark, row)
				}
			}
		}
	}
}

// In a narrow list, the right part of a row (the clients, the age) takes
// the columns of the name, and two sessions with different names then look
// the same. The name is what tells them apart, so a row that does not have
// room for all of the head drops the age, then the clients. The mark of the
// state stays.
func TestSessionPickerNarrowRowKeepsTheName(t *testing.T) {
	m := newSessionPickerModel(nil, "Live sessions")
	started := time.Now().Add(-3 * time.Hour)
	entry := func(id uint64, name string) SessionEntry {
		return SessionEntry{ID: id, Name: name, Clients: 2, Started: started, State: osc7501.StateBlocked, Kind: osc7501.KindPermission}
	}
	row := func(e SessionEntry, width int) string {
		t.Helper()
		got := stripAnsi(m.renderRow(PopupItem{Meta: pickerRow{entry: e, selectable: true}}, width, false))
		if w := lipgloss.Width(got); w > width {
			t.Errorf("the row has %d columns, want %d at most: %q", w, width, got)
		}
		if mark := sessionStatusMark(e.State); !strings.Contains(got, mark) {
			t.Errorf("the row is %q, want the mark %q", got, mark)
		}
		return got
	}
	has := func(got string, parts ...string) bool {
		for _, part := range parts {
			if !strings.Contains(got, part) {
				return false
			}
		}
		return true
	}

	// A list of 24 columns: the list of a terminal with 36 columns.
	for _, e := range []SessionEntry{entry(3, "api-server"), entry(4, "web-client")} {
		if got := row(e, 24); !has(got, sessionHead(e)) {
			t.Errorf("the row is %q, want all of the head %q", got, sessionHead(e))
		}
	}
	// Two names that are different only at the end, with no age. The row
	// has room for ten columns of the head and the clients, and the two
	// rows would then be the same. All of the head comes first.
	api, web := entry(3, "project-api"), entry(4, "project-web")
	api.Started, web.Started = time.Time{}, time.Time{}
	for _, e := range []SessionEntry{api, web} {
		if got := row(e, 28); !has(got, sessionHead(e)) || has(got, "clients") {
			t.Errorf("the row is %q, want all of the head %q and no clients", got, sessionHead(e))
		}
	}

	// The age goes before the clients.
	if got := row(entry(3, "api-server"), 34); !has(got, "api-server (3)", "2 clients") || has(got, "3h") {
		t.Errorf("the row is %q, want the name, the clients and no age", got)
	}
	// A row with room has all of the right part.
	for _, width := range []int{37, 74} {
		if got := row(entry(3, "api-server"), width); !has(got, "api-server (3)", "2 clients · 3h") {
			t.Errorf("width %d: the row is %q, want the name, the clients and the age", width, got)
		}
	}
	// A head that is too long for the row is cut, and the row then has the
	// right part: it keeps ten columns of the head.
	long := entry(3, strings.Repeat("long-name-", 8))
	if got := row(long, 60); !has(got, "● long-name-", "…", "2 clients · 3h") {
		t.Errorf("the row is %q, want the start of the name, the clients and the age", got)
	}
}
