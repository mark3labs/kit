package osc7501

import (
	"encoding/base64"
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"
)

func b64(s string) string { return base64.StdEncoding.EncodeToString([]byte(s)) }

func TestEncode(t *testing.T) {
	tests := []struct {
		name   string
		report Report
		want   string
	}{
		{
			name:   "the example of the issue",
			report: Report{State: StateBlocked, Kind: KindQuestion, App: "kit", Msg: "Answer needed"},
			want:   "\x1b]7501;state=blocked:kind=question:app=kit:msg=" + b64("Answer needed") + "\x1b\\",
		},
		{
			name:   "a root record with no text",
			report: Report{State: StateIdle, App: "kit"},
			want:   "\x1b]7501;state=idle:app=kit\x1b\\",
		},
		{
			name:   "a child record with a title",
			report: Report{State: StateWorking, ID: "job/3", Title: "Job shell"},
			want:   "\x1b]7501;state=working:id=job/3:title=" + b64("Job shell") + "\x1b\\",
		},
		{
			name:   "kind goes only with blocked",
			report: Report{State: StateWorking, Kind: KindAuth},
			want:   "\x1b]7501;state=working\x1b\\",
		},
		{
			name:   "a kind that is not known is left out",
			report: Report{State: StateBlocked, Kind: "coffee"},
			want:   "\x1b]7501;state=blocked\x1b\\",
		},
		{
			name:   "an app name that is not correct is left out",
			report: Report{State: StateDone, App: "kit code"},
			want:   "\x1b]7501;state=done\x1b\\",
		},
		{
			name:   "clear has only the ID",
			report: Report{State: StateClear, ID: "sub", App: "kit", Msg: "x"},
			want:   "\x1b]7501;state=clear:id=sub\x1b\\",
		},
		{name: "a state that is not known", report: Report{State: "sleeping"}, want: ""},
		{name: "an ID that is not correct", report: Report{State: StateIdle, ID: "a//b"}, want: ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Encode(tt.report); got != tt.want {
				t.Errorf("Encode() = %q, want %q", got, tt.want)
			}
		})
	}
	if ClearAll != "\x1b]7501;state=clear\x1b\\" {
		t.Errorf("ClearAll = %q", ClearAll)
	}
}

// A report that Encode makes must be one that a terminal accepts.
func TestEncodeIsAccepted(t *testing.T) {
	long := strings.Repeat("é", 3000)
	reports := []Report{
		{State: StateIdle, App: "kit"},
		{State: StateBlocked, Kind: KindPermission, App: "kit", Msg: "Approval needed"},
		{State: StateError, App: "kit", Msg: long},
		{State: StateWorking, ID: "sub/subagent-0123456789abcdef", Title: long, Msg: "line 1\nline 2\ttab\x1b[31m"},
	}
	for _, r := range reports {
		seq := Encode(r)
		if len(seq) > MaxSequenceBytes {
			t.Fatalf("the sequence for %q has %d bytes", r.State, len(seq))
		}
		tr := NewTracker()
		tr.Feed([]byte(seq))
		recs := tr.Records()
		if len(recs) != 1 {
			t.Fatalf("the terminal ignored %q", seq)
		}
		got := recs[0]
		if got.State != r.State || got.ID != r.ID || got.Kind != r.Kind || got.App != r.App {
			t.Errorf("record = %+v, sent %+v", got, r)
		}
		if got.Msg != CleanText(r.Msg, MaxMsgBytes) || got.Title != CleanText(r.Title, MaxTitleBytes) {
			t.Errorf("the text changed on the way: %q / %q", got.Title, got.Msg)
		}
	}
}

func TestCleanText(t *testing.T) {
	tests := []struct {
		name string
		in   string
		max  int
		want string
	}{
		{"plain text", "Retry 2", 100, "Retry 2"},
		{"control characters", "a\nb\tc\x00d\x7fe\u0085f", 100, "a b c d e f"},
		{"an escape sequence", "\x1b]7501;state=done\x1b\\ok", 100, "]7501;state=done \\ok"},
		{"bytes that are not UTF-8", "a\xffb", 100, "a b"},
		{"space at the ends", "  hello \n", 100, "hello"},
		{"a cut on a rune boundary", "ééé", 5, "éé"},
		{"a cut that leaves no half rune", "aé", 2, "a"},
		{"a cut that ends at a space", "ab cd", 3, "ab"},
		{"exactly the limit", "abc", 3, "abc"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := CleanText(tt.in, tt.max)
			if got != tt.want {
				t.Errorf("CleanText(%q, %d) = %q, want %q", tt.in, tt.max, got, tt.want)
			}
			if len(got) > tt.max || !utf8.ValidString(got) {
				t.Errorf("CleanText(%q, %d) = %q: too long or not UTF-8", tt.in, tt.max, got)
			}
		})
	}
}

func TestDisplayText(t *testing.T) {
	tests := []struct{ name, in, want string }{
		{"plain text", "Approval needed", "Approval needed"},
		{"a right-to-left override", "safe\u202egnp.exe", "safegnp.exe"},
		{"isolates and marks", "\u2066a\u2069\u200eb\u200f", "ab"},
		{"zero-width characters", "a\u200bb\ufeffc", "abc"},
		{"line separators", "a\u2028b\u2029c", "abc"},
		{"control characters", "a\x1b[31mb\nc", "a [31mb c"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := DisplayText(tt.in); got != tt.want {
				t.Errorf("DisplayText(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}

func TestValidID(t *testing.T) {
	valid := []string{"a", "build/test", "sub/subagent-0123456789abcdef", "A_b.c+d-e", strings.Repeat("a", 32),
		"1/2/3/4/5/6/7/8"}
	invalid := []string{"", "/", "a/", "/a", "a//b", "a b", "a:b", "é", strings.Repeat("a", 33),
		"1/2/3/4/5/6/7/8/9", strings.Repeat(strings.Repeat("a", 32)+"/", 4) + "a"}
	for _, id := range valid {
		if !ValidID(id) {
			t.Errorf("ValidID(%q) = false", id)
		}
	}
	for _, id := range invalid {
		if ValidID(id) {
			t.Errorf("ValidID(%q) = true", id)
		}
	}
}

func TestSegment(t *testing.T) {
	tests := []struct{ in, want string }{
		{"subagent-0123456789abcdef", "subagent-0123456789abcdef"},
		{"a/b c", "a-b-c"},
		{"", ""},
		{strings.Repeat("x", 40), strings.Repeat("x", 32)},
		{"é", "--"},
	}
	for _, tt := range tests {
		got := Segment(tt.in)
		if got != tt.want {
			t.Errorf("Segment(%q) = %q, want %q", tt.in, got, tt.want)
		}
		if got != "" && !ValidID("x/"+got) {
			t.Errorf("Segment(%q) = %q, which is not a correct segment", tt.in, got)
		}
	}
}

func ExampleEncode() {
	fmt.Printf("%q\n", Encode(Report{State: StateWorking, App: "kit", Msg: "bash"}))
	// Output: "\x1b]7501;state=working:app=kit:msg=YmFzaA==\x1b\\"
}
