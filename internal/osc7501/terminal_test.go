package osc7501

import (
	"bytes"
	"fmt"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"
)

// report builds a sequence from the body of a report, with ESC \ at the end.
func report(body string) string { return "\x1b]7501;" + body + "\x1b\\" }

func feed(t *testing.T, parts ...string) *Tracker {
	t.Helper()
	tr := NewTracker()
	for _, p := range parts {
		tr.Feed([]byte(p))
	}
	return tr
}

func root(t *testing.T, tr *Tracker) Record {
	t.Helper()
	rec, ok := tr.Root()
	if !ok {
		t.Fatalf("no root record; records: %+v", tr.Records())
	}
	return rec
}

// The examples of the specification, revision 0.4.
func TestTrackerSpecificationExamples(t *testing.T) {
	t.Run("one program", func(t *testing.T) {
		tr := feed(t,
			report("state=working:app=brew:msg=SW5zdGFsbGluZyB1cGRhdGVz"),
			report("state=blocked:kind=auth:app=brew:msg=UGFzc3dvcmQgcmVxdWlyZWQgdG8gaW5zdGFsbCB1cGRhdGVz"),
		)
		rec := root(t, tr)
		if rec.State != StateBlocked || rec.Kind != KindAuth || rec.App != "brew" ||
			rec.Msg != "Password required to install updates" {
			t.Fatalf("root = %+v", rec)
		}
		tr.Feed([]byte(report("state=done:app=brew:msg=VXBncmFkZWQgMTIgcGFja2FnZXM=")))
		if rec := root(t, tr); rec.State != StateDone || rec.Msg != "Upgraded 12 packages" || rec.Kind != "" {
			t.Fatalf("root = %+v", rec)
		}
	})

	t.Run("several records", func(t *testing.T) {
		tr := feed(t,
			report("state=working:app=deploy:msg=RGVwbG95aW5nIHYyLjQuMQ=="),
			report("state=working:id=us-east:title=VVMgRWFzdA==:progress=40:msg=UHVzaGluZyBpbWFnZQ=="),
			report("state=blocked:kind=permission:id=eu-west:title=RVUgV2VzdA==:msg=QXBwcm92ZSBkZXBsb3kgdG8gZXUtd2VzdCAocHJvZHVjdGlvbik/"),
		)
		recs := tr.Records()
		if len(recs) != 3 {
			t.Fatalf("got %d records, want 3: %+v", len(recs), recs)
		}
		if recs[0].ID != "" || recs[0].Msg != "Deploying v2.4.1" || recs[0].Progress != -1 {
			t.Errorf("root = %+v", recs[0])
		}
		if recs[1].ID != "eu-west" || recs[1].Kind != KindPermission ||
			recs[1].Msg != "Approve deploy to eu-west (production)?" {
			t.Errorf("eu-west = %+v", recs[1])
		}
		if recs[2].ID != "us-east" || recs[2].Title != "US East" || recs[2].Progress != 40 {
			t.Errorf("us-east = %+v", recs[2])
		}
		tr.Feed([]byte(report("state=clear:id=us-east") + report("state=clear:id=eu-west")))
		if recs := tr.Records(); len(recs) != 1 || recs[0].ID != "" {
			t.Fatalf("after the clears: %+v", recs)
		}
	})

	t.Run("the shell function", func(t *testing.T) {
		// No app, and BEL can end a sequence.
		tr := feed(t, "\x1b]7501;state=working:msg=U3luY2luZyBwaG90b3M=\x07")
		if rec := root(t, tr); rec.State != StateWorking || rec.Msg != "Syncing photos" {
			t.Fatalf("root = %+v", rec)
		}
	})
}

func TestParseReport(t *testing.T) {
	msg := func(n int) string { return b64(strings.Repeat("a", n)) }
	tests := []struct {
		name string
		body string
		ok   bool
		want Record
	}{
		{name: "a report replaces the record fully", body: "state=idle", ok: true,
			want: Record{Report: Report{State: StateIdle}, Progress: -1}},
		{name: "space around keys and values", body: " state = working : app = kit ", ok: true,
			want: Record{Report: Report{State: StateWorking, App: "kit"}, Progress: -1}},
		{name: "a key that is not known is ignored", body: "state=done:colour=red", ok: true,
			want: Record{Report: Report{State: StateDone}, Progress: -1}},
		{name: "the last value of a key is used", body: "state=idle:state=done", ok: true,
			want: Record{Report: Report{State: StateDone}, Progress: -1}},
		{name: "a pair that is not correct is skipped", body: "nonsense:=x:Key=1:app=kit!:state=idle", ok: true,
			want: Record{Report: Report{State: StateIdle}, Progress: -1}},
		{name: "padding is optional", body: "state=done:msg=" + strings.TrimRight(b64("ab"), "="), ok: true,
			want: Record{Report: Report{State: StateDone, Msg: "ab"}, Progress: -1}},
		{name: "kind goes only with blocked", body: "state=working:kind=auth", ok: true,
			want: Record{Report: Report{State: StateWorking}, Progress: -1}},
		{name: "a kind that is not known is absent", body: "state=blocked:kind=coffee", ok: true,
			want: Record{Report: Report{State: StateBlocked}, Progress: -1}},
		{name: "progress with blocked", body: "state=blocked:progress=100", ok: true,
			want: Record{Report: Report{State: StateBlocked}, Progress: 100}},
		{name: "progress that is too large is absent", body: "state=working:progress=101", ok: true,
			want: Record{Report: Report{State: StateWorking}, Progress: -1}},
		{name: "progress that is not a number is absent", body: "state=working:progress=4.5", ok: true,
			want: Record{Report: Report{State: StateWorking}, Progress: -1}},
		{name: "progress goes only with working and blocked", body: "state=done:progress=50", ok: true,
			want: Record{Report: Report{State: StateDone}, Progress: -1}},
		{name: "an app name from outside the set is absent", body: "state=idle:app=a/b", ok: true,
			want: Record{Report: Report{State: StateIdle}, Progress: -1}},
		{name: "clear with an ID", body: "state=clear:id=job/1", ok: true,
			want: Record{Report: Report{State: StateClear, ID: "job/1"}, Progress: -1}},
		{name: "the largest msg", body: "state=done:msg=" + msg(MaxMsgBytes), ok: true,
			want: Record{Report: Report{State: StateDone, Msg: strings.Repeat("a", MaxMsgBytes)}, Progress: -1}},
		{name: "the last ID is used", body: "state=idle:id=job!1:id=job/1", ok: true,
			want: Record{Report: Report{State: StateIdle, ID: "job/1"}, Progress: -1}},

		{name: "the feature query", body: "?"},
		{name: "no state", body: "app=kit"},
		{name: "a state that is not known", body: "state=sleeping"},
		{name: "an ID that is not correct", body: "state=idle:id=a//b"},
		{name: "an empty ID", body: "state=idle:id="},
		{name: "an ID with a byte from outside the value set", body: "state=idle:id=job!1"},
		{name: "a clear with an ID that is not correct", body: "state=clear:id=job!1"},
		{name: "an ID with no value", body: "state=clear:id"},
		{name: "a last ID that is not correct", body: "state=idle:id=job/1:id=job!1"},
		{name: "an ID that is too deep", body: "state=idle:id=1/2/3/4/5/6/7/8/9"},
		{name: "a key that is too long", body: "state=idle:" + strings.Repeat("k", 17) + "=1"},
		{name: "an app name that is too long", body: "state=idle:app=" + strings.Repeat("a", 33)},
		{name: "a msg that is too long", body: "state=done:msg=" + msg(MaxMsgBytes+1)},
		{name: "a title that is too long", body: "state=done:title=" + msg(MaxTitleBytes+1)},
		{name: "base64 that does not decode", body: "state=done:msg=a"},
		{name: "the URL alphabet of base64", body: "state=done:msg=" + "_-_-"},
		{name: "a newline in msg", body: "state=done:msg=" + b64("a\nb")},
		{name: "an escape in title", body: "state=done:title=" + b64("\x1b[31m")},
		{name: "a C1 control in msg", body: "state=done:msg=" + b64("a\u0085b")},
		{name: "a msg that is not UTF-8", body: "state=done:msg=" + b64("\xff\xfe")},
		{name: "a clear with a bad msg", body: "state=clear:msg=" + b64("a\nb")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := parseReport([]byte(tt.body))
			if ok != tt.ok {
				t.Fatalf("parseReport(%q) ok = %v, want %v", tt.body, ok, tt.ok)
			}
			if ok && got != tt.want {
				t.Errorf("parseReport(%q) = %+v, want %+v", tt.body, got, tt.want)
			}
		})
	}
}

// A report that the terminal ignores must not change a record.
func TestTrackerIgnoredReportChangesNothing(t *testing.T) {
	tr := feed(t, report("state=blocked:kind=question:app=kit"))
	version := tr.Version()
	tr.Feed([]byte(report("state=done:msg=" + b64("a\nb"))))
	tr.Feed([]byte(report("state=idle:id=bad//id")))
	// A pair that is not correct is skipped. If the ID pair were skipped
	// too, these reports would be for the root record: the first would
	// replace it, and the second would remove all records.
	tr.Feed([]byte(report("state=idle:id=job!1")))
	tr.Feed([]byte(report("state=clear:id=job!1")))
	tr.Feed([]byte("\x1b]7501;?\x1b\\"))
	if rec := root(t, tr); rec.State != StateBlocked || rec.Kind != KindQuestion {
		t.Errorf("root = %+v", rec)
	}
	if tr.Version() != version {
		t.Errorf("the version changed for reports that were ignored")
	}
}

func TestTrackerClear(t *testing.T) {
	tr := feed(t,
		report("state=working:app=kit"),
		report("state=working:id=sub/a"),
		report("state=working:id=sub/a/x"),
		report("state=working:id=sub/b"),
		report("state=working:id=subway"),
		report("state=working:id=job/1"),
	)
	ids := func() string {
		var out []string
		for _, r := range tr.Records() {
			out = append(out, "["+r.ID+"]")
		}
		return strings.Join(out, "")
	}

	tr.Feed([]byte(report("state=clear:id=sub/a")))
	if got := ids(); got != "[][job/1][sub/b][subway]" {
		t.Errorf("after clear of sub/a: %s", got)
	}
	// A parent does not have to exist, and "sub" is not a parent of "subway".
	tr.Feed([]byte(report("state=clear:id=sub")))
	if got := ids(); got != "[][job/1][subway]" {
		t.Errorf("after clear of sub: %s", got)
	}
	tr.Feed([]byte(ClearAll))
	if got := ids(); got != "" {
		t.Errorf("after clear of all: %s", got)
	}
}

func TestTrackerSummary(t *testing.T) {
	if _, ok := NewTracker().Summary(); ok {
		t.Errorf("an empty set has a summary")
	}
	tests := []struct {
		name    string
		reports []string
		wantID  string
		want    State
	}{
		{"the root record alone", []string{"state=idle:app=kit"}, "", StateIdle},
		{"idle at the prompt while a job runs", []string{"state=idle:app=kit", "state=working:id=job/1"}, "job/1", StateWorking},
		{"a result is ready while a job runs", []string{"state=done:app=kit", "state=working:id=job/1"}, "", StateDone},
		{"a worker is blocked", []string{"state=working:app=kit", "state=blocked:id=sub/b", "state=error:id=sub/a"}, "sub/b", StateBlocked},
		{"the root record is first among equals", []string{"state=working:id=job/1", "state=working:app=kit"}, "", StateWorking},
		{"the lowest ID is first among children", []string{"state=idle", "state=working:id=job/2", "state=working:id=job/1"}, "job/1", StateWorking},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tr := NewTracker()
			for _, body := range tt.reports {
				tr.Feed([]byte(report(body)))
			}
			got, ok := tr.Summary()
			if !ok || got.ID != tt.wantID || got.State != tt.want {
				t.Errorf("Summary() = %q %q (%v), want %q %q", got.ID, got.State, ok, tt.wantID, tt.want)
			}
		})
	}
}

func TestTrackerFullResetRemovesAllRecords(t *testing.T) {
	tr := feed(t, report("state=done:app=kit"), report("state=working:id=job/1"))
	tr.Feed([]byte("text\x1b"))
	if n := tr.Resets(); n != 0 {
		t.Errorf("%d resets before the end of the sequence, want 0", n)
	}
	tr.Feed([]byte("c"))
	if recs := tr.Records(); len(recs) != 0 {
		t.Errorf("records after RIS: %+v", recs)
	}
	// A reset counts also when there is no record to remove: a terminal
	// that gets it after a replay has no records.
	tr.Feed([]byte("\x1bc"))
	if n := tr.Resets(); n != 2 {
		t.Errorf("%d resets, want 2", n)
	}
	// A soft reset, and a "c" that follows a different sequence, do nothing.
	tr = feed(t, report("state=done:app=kit"), "\x1b[!p\x1b(c\x1b[c")
	if recs := tr.Records(); len(recs) != 1 {
		t.Errorf("records after DECSTR: %+v", recs)
	}
	if n := tr.Resets(); n != 0 {
		t.Errorf("%d resets after DECSTR, want 0", n)
	}
}

func TestTrackerKeepsTheNewestRecords(t *testing.T) {
	tr := NewTracker()
	for i := range MaxRecords {
		tr.Feed([]byte(report(fmt.Sprintf("state=working:id=job/%d", i))))
	}
	// A report for job/0 makes job/1 the record that changed least recently.
	tr.Feed([]byte(report("state=done:id=job/0")))
	tr.Feed([]byte(report("state=working:id=job/new")))

	recs := tr.Records()
	if len(recs) != MaxRecords {
		t.Fatalf("got %d records, want %d", len(recs), MaxRecords)
	}
	have := map[string]State{}
	for _, r := range recs {
		have[r.ID] = r.State
	}
	if _, ok := have["job/1"]; ok {
		t.Errorf("job/1 was not removed")
	}
	if have["job/0"] != StateDone || have["job/new"] != StateWorking {
		t.Errorf("job/0 = %q, job/new = %q", have["job/0"], have["job/new"])
	}
}

// The PTY gives the output in parts of any size.
func TestTrackerSequenceInParts(t *testing.T) {
	stream := "before" + report("state=working:app=kit:msg="+b64("bash")) + "middle\x1b[31m" +
		"\x1b]7501;state=done:app=kit\x07" + "after"
	for size := 1; size <= len(stream); size++ {
		tr := NewTracker()
		var kept []byte
		for start := 0; start < len(stream); start += size {
			end := min(start+size, len(stream))
			kept = tr.Filter(kept, []byte(stream[start:end]))
		}
		if rec := root(t, tr); rec.State != StateDone || rec.Msg != "" {
			t.Fatalf("part size %d: root = %+v", size, rec)
		}
		if got, want := string(kept), "beforemiddle\x1b[31mafter"; got != want {
			t.Fatalf("part size %d: kept %q, want %q", size, got, want)
		}
	}
}

func TestTrackerFilterKeepsOtherSequences(t *testing.T) {
	tests := []struct{ name, in, want string }{
		{"plain text", "hello", "hello"},
		{"a colour", "\x1b[1;31mred\x1b[0m", "\x1b[1;31mred\x1b[0m"},
		{"a hyperlink", "\x1b]8;;https://example.com\x1b\\link\x1b]8;;\x1b\\", "\x1b]8;;https://example.com\x1b\\link\x1b]8;;\x1b\\"},
		{"a title that ends with BEL", "\x1b]0;title\x07x", "\x1b]0;title\x07x"},
		{"an OSC with a number that starts the same", "\x1b]750;x\x1b\\\x1b]75019;y\x07", "\x1b]750;x\x1b\\\x1b]75019;y\x07"},
		{"an OSC 7501 with no body", "\x1b]7501\x1b\\x", "\x1b]7501\x1b\\x"},
		{"two ESC, then a report", "\x1b\x1b]7501;state=idle\x1b\\x", "\x1bx"},
		{"an image for the Kitty protocol", "\x1b_Ga=T,f=100;AAAA\x1b\\", "\x1b_Ga=T,f=100;AAAA\x1b\\"},
		{"a report that an ESC stops", "\x1b]7501;state=done\x1b[31mred", "\x1b[31mred"},
		{"a report with a bad state is removed too", "a" + report("state=sleeping") + "b", "ab"},
		{"a report in a report", "\x1b]7501;state=done\x1b]7501;state=idle\x1b\\x", "x"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tr := NewTracker()
			if got := string(tr.Filter(nil, []byte(tt.in))); got != tt.want {
				t.Errorf("Filter(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}

	t.Run("a report that an ESC stops is ignored", func(t *testing.T) {
		tr := feed(t, "\x1b]7501;state=done\x1b[31mred")
		if recs := tr.Records(); len(recs) != 0 {
			t.Errorf("records: %+v", recs)
		}
	})
	t.Run("the report after a stopped report is used", func(t *testing.T) {
		tr := feed(t, "\x1b]7501;state=done\x1b]7501;state=idle\x1b\\")
		if rec := root(t, tr); rec.State != StateIdle {
			t.Errorf("root = %+v", rec)
		}
	})
}

// A sequence is 4096 bytes at most, from OSC through ST. A longer one is
// ignored, and the scanner must not keep its bytes.
func TestTrackerSequenceLimit(t *testing.T) {
	// "state=idle:x=" and a value that fills the sequence to exactly n bytes.
	sequence := func(n int, st string) string {
		head := "\x1b]7501;state=idle:x="
		return head + strings.Repeat("a", n-len(head)-len(st)) + st
	}

	for _, st := range []string{"\x1b\\", "\x07"} {
		tr := feed(t, sequence(MaxSequenceBytes, st))
		if _, ok := tr.Root(); !ok {
			t.Errorf("a sequence of %d bytes that ends with %q was ignored", MaxSequenceBytes, st)
		}

		tr = NewTracker()
		kept := tr.Filter(nil, []byte(sequence(MaxSequenceBytes+1, st)+"after"))
		if _, ok := tr.Root(); ok {
			t.Errorf("a sequence of %d bytes that ends with %q was used", MaxSequenceBytes+1, st)
		}
		if string(kept) != "after" {
			t.Errorf("after a long sequence the filter kept %q", kept)
		}
	}

	// A sequence with no end must not make the scanner keep bytes.
	tr := NewTracker()
	chunk := bytes.Repeat([]byte("a"), 64*1024)
	tr.Feed([]byte("\x1b]7501;state=idle:x="))
	for range 16 {
		tr.Feed(chunk)
	}
	if n := cap(tr.scan.held); n > 2*MaxSequenceBytes {
		t.Errorf("the scanner holds %d bytes for a sequence with no end", n)
	}
	tr.Feed([]byte("\x07" + report("state=done")))
	if rec := root(t, tr); rec.State != StateDone {
		t.Errorf("root after the long sequence = %+v", rec)
	}
}

func TestTrackerReplay(t *testing.T) {
	src := feed(t,
		report("state=blocked:kind=permission:app=kit:msg="+b64("Approval needed")),
		report("state=working:id=sub/a:title="+b64("reviewer")+":progress=40"),
		report("state=working:id=job/1:colour=red"),
		report("state=clear:id=job/1"),
	)
	parts, version := src.Replay(MaxSequenceBytes)
	if version != src.Version() {
		t.Errorf("replay version %d, tracker version %d", version, src.Version())
	}
	if len(parts) != 1 {
		t.Fatalf("a small replay has %d parts", len(parts))
	}
	replay := parts[0]
	if !bytes.HasPrefix(replay, []byte(ClearAll)) {
		t.Fatalf("the replay does not start with a clear: %q", replay)
	}

	// A terminal that has old records gets exactly the record set.
	dst := feed(t, report("state=error:app=other"), report("state=done:id=old"))
	dst.Feed(replay)
	got, want := dst.Records(), src.Records()
	if len(got) != len(want) {
		t.Fatalf("got %d records, want %d: %+v", len(got), len(want), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("record %d = %+v, want %+v", i, got[i], want[i])
		}
	}

	// The replay of an empty set is the clear only.
	empty, _ := NewTracker().Replay(MaxSequenceBytes)
	if len(empty) != 1 || string(empty[0]) != ClearAll {
		t.Errorf("replay of an empty set = %q", empty)
	}
}

// A full record set is larger than one write of a link with a size limit. The
// replay comes in parts, and each part can go to the terminal alone: other
// output between two parts must not break a report.
func TestTrackerReplayInParts(t *testing.T) {
	const partBytes = 16 * 1024
	src := NewTracker()
	text := strings.Repeat("x", MaxMsgBytes)
	for i := range MaxRecords {
		src.Feed([]byte(report(fmt.Sprintf("state=working:id=job/%d:msg=%s", i, b64(text)))))
	}
	if len(src.Records()) != MaxRecords {
		t.Fatalf("the set has %d records", len(src.Records()))
	}

	parts, _ := src.Replay(partBytes)
	if len(parts) < 2 {
		t.Fatalf("a replay of %d large records has %d parts", MaxRecords, len(parts))
	}
	dst := NewTracker()
	for i, part := range parts {
		if len(part) == 0 || len(part) > partBytes {
			t.Fatalf("part %d has %d bytes", i, len(part))
		}
		dst.Feed(part)
		// Output of the program between two parts.
		dst.Feed([]byte("live \x1b[1moutput\x1b[0m"))
	}
	got, want := dst.Records(), src.Records()
	if len(got) != len(want) {
		t.Fatalf("got %d records, want %d", len(got), len(want))
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("record %d = %+v, want %+v", i, got[i], want[i])
		}
	}

	// A limit that is too small for one sequence does not divide it.
	small, _ := src.Replay(1)
	for i, part := range small {
		if tr := NewTracker(); i > 0 {
			tr.Feed(part)
			if len(tr.Records()) == 0 {
				t.Fatalf("part %d has no complete report", i)
			}
		}
	}
}

// A record goes out in a replay as the Tracker has it. CleanText is for a new
// report. It changes text that the parser accepts (the replacement character,
// a space at an end), and the receiver would then have a different record.
func TestTrackerReplayKeepsTheTextOfARecord(t *testing.T) {
	odd := " a" + string(utf8.RuneError) + "b "
	src := feed(t,
		report("state=working:app=kit:msg="+b64(odd)+":title="+b64("  two  spaces  ")),
		report("state=done:id=a:msg="+b64(" ")),
	)
	if rec := root(t, src); rec.Msg != odd {
		t.Fatalf("the parser changed the text: %q", rec.Msg)
	}

	dst := NewTracker()
	parts, _ := src.Replay(MaxSequenceBytes)
	for _, part := range parts {
		dst.Feed(part)
	}
	if got, want := dst.Records(), src.Records(); !slices.Equal(got, want) {
		t.Fatalf("after the replay the receiver has %+v, want %+v", got, want)
	}
	// A new report is cleaned as before.
	if got, want := Encode(Report{State: StateDone, Msg: odd}), Encode(Report{State: StateDone, Msg: "a b"}); got != want {
		t.Errorf("Encode did not clean the text: %q", got)
	}
}

// A terminal with a full set removes the record that it got first. The replay
// must thus give the records in the order of their last change. With a
// different order, the terminal and the Tracker remove different records when
// the next record comes.
func TestTrackerReplayKeepsTheOrderOfChange(t *testing.T) {
	src := NewTracker()
	for i := 1; i < MaxRecords; i++ {
		src.Feed([]byte(report(fmt.Sprintf("state=idle:id=job/%d", i))))
	}
	// The root record is the newest record, and the first one in ID order.
	src.Feed([]byte(report("state=blocked:kind=permission:app=kit")))

	dst := NewTracker()
	parts, _ := src.Replay(MaxSequenceBytes)
	for _, part := range parts {
		dst.Feed(part)
	}
	if got, want := dst.Records(), src.Records(); !slices.Equal(got, want) {
		t.Fatalf("after the replay: got %d records, want %d", len(got), len(want))
	}

	// One more record: each set removes its oldest record.
	next := []byte(report("state=working:id=job/new"))
	src.Feed(next)
	dst.Feed(next)
	if rec, ok := dst.Root(); !ok || rec.State != StateBlocked {
		t.Errorf("the terminal removed the newest record: root = %+v, %v", rec, ok)
	}
	if got, want := dst.Records(), src.Records(); !slices.Equal(got, want) {
		t.Errorf("the two sets removed different records")
	}

	// A record that changes again goes to the end.
	src = feed(t, report("state=idle:id=a"), report("state=idle:id=b"), report("state=done:id=a"))
	parts, _ = src.Replay(MaxSequenceBytes)
	want := ClearAll + Encode(Report{State: StateIdle, ID: "b"}) + Encode(Report{State: StateDone, ID: "a"})
	if got := string(bytes.Join(parts, nil)); got != want {
		t.Errorf("replay = %q, want %q", got, want)
	}
}

// A link sends each result of Relay in one write. No result must end in the
// middle of a report.
func TestTrackerRelayKeepsEachReportWhole(t *testing.T) {
	for _, st := range []string{"\x1b\\", "\x07"} {
		seq := "\x1b]7501;state=blocked:kind=permission:app=kit" + st
		stream := "before\x1b[31m" + seq + "after"
		start := strings.Index(stream, seq)
		end := start + len(seq)
		for cut := 0; cut <= len(stream); cut++ {
			tr := NewTracker()
			first := tr.Relay(nil, []byte(stream[:cut]))
			second := tr.Relay(nil, []byte(stream[cut:]))
			if got := string(first) + string(second); got != stream {
				t.Fatalf("cut at %d: the two results are %q, want the stream", cut, got)
			}
			want := cut
			switch {
			case cut > start && cut < end:
				// All of the sequence waits for its end.
				want = start
			case cut > 0 && stream[cut-1] == esc:
				// An ESC waits for the byte that says what it starts.
				want = cut - 1
			}
			if len(first) != want {
				t.Fatalf("cut at %d: the first result is %q, want %d bytes", cut, first, want)
			}
			if rec := root(t, tr); rec.State != StateBlocked {
				t.Fatalf("cut at %d: root = %+v", cut, rec)
			}
		}
	}
}

// The fault that Relay prevents. The output goes through a link in two
// writes, the two writes divide a report, and a replay goes between them. If
// the first write had the start of the report, the replay would stop the
// report there. The receiver would then keep the old state from the replay.
func TestTrackerReplayBetweenTwoRelayWrites(t *testing.T) {
	blocked := report("state=blocked:kind=permission:app=kit")
	for cut := 1; cut < len(blocked); cut++ {
		src := feed(t, report("state=working:app=kit"))
		dst := NewTracker() // the Tracker or the terminal at the other end

		dst.Feed(src.Relay(nil, []byte(blocked[:cut])))
		parts, version := src.Replay(MaxSequenceBytes)
		for _, part := range parts {
			dst.Feed(part)
		}
		// The sender compares the versions here. They are the same: the
		// report is not complete, so no new replay follows.
		if src.Version() != version {
			t.Fatalf("cut at %d: the version changed before the report was complete", cut)
		}
		dst.Feed(src.Relay(nil, []byte(blocked[cut:])))

		if got, want := dst.Records(), src.Records(); !slices.Equal(got, want) {
			t.Fatalf("cut at %d: the receiver has %+v, the sender has %+v", cut, got, want)
		}
		if rec := root(t, dst); rec.State != StateBlocked {
			t.Fatalf("cut at %d: the receiver has root %+v", cut, rec)
		}
	}
}

// Relay changes when bytes go on, and never which bytes. That includes a
// sequence that is no report: one that is stopped, or one that is too long.
func TestTrackerRelayPassesAllBytes(t *testing.T) {
	long := "\x1b]7501;state=idle:x=" + strings.Repeat("a", 2*MaxSequenceBytes)
	tests := []struct {
		stream string
		// held is the number of bytes at the end that wait in the Tracker:
		// the start of a sequence that has no end yet.
		held int
	}{
		{stream: "plain text"},
		{stream: "\x1b[1mbold\x1b[0m \x1b]0;title\x07 \x1b]7;file://host/dir\x1b\\ \x1b]75;x\x07"},
		{stream: "a sequence that is stopped \x1b]7501;state=wor\x1b[31mred"},
		{stream: "two reports " + report("state=working") + report("state=done:id=a") + " end"},
		{stream: "the feature query \x1b]7501;?\x1b\\ end"},
		{stream: "\x1b\x1b]7501;state=done\x07"},
		{stream: long + "\x07after"},
		{stream: long + "\x1b\\after"},
		{stream: long + "\x1b]7501;state=done\x07after"},
		{stream: "an end in a sequence \x1b]7501;state=idle", held: len("\x1b]7501;state=idle")},
		{stream: "an end in a terminator " + "\x1b]7501;state=idle\x1b", held: len("\x1b]7501;state=idle\x1b")},
		{stream: "an end after an ESC \x1b", held: 1},
		{stream: long + "\x1b", held: 1},
	}
	for i, tt := range tests {
		stream := tt.stream
		// What Filter keeps does not change when Relay runs in the same read.
		wantKept := string(NewTracker().Filter(nil, []byte(stream)))
		wantRecords := feed(t, stream).Records()
		wantRelay := stream[:len(stream)-tt.held]
		for _, size := range []int{1, 2, 3, 7, 100, MaxSequenceBytes, len(stream)} {
			tr := NewTracker()
			var kept, all, relay []byte
			for start := 0; start < len(stream); start += size {
				part := []byte(stream[start:min(start+size, len(stream))])
				kept, relay = tr.FilterRelay(kept, relay[:0], part)
				if len(relay) > len(part)+MaxSequenceBytes {
					t.Fatalf("stream %d, part size %d: a result of %d bytes for a part of %d", i, size, len(relay), len(part))
				}
				all = append(all, relay...)
			}
			if string(all) != wantRelay {
				t.Fatalf("stream %d, part size %d: relayed %d bytes, want %d: %q", i, size, len(all), len(wantRelay), all)
			}
			if string(kept) != wantKept {
				t.Fatalf("stream %d, part size %d: kept %q, want %q", i, size, kept, wantKept)
			}
			if got := tr.Records(); !slices.Equal(got, wantRecords) {
				t.Fatalf("stream %d, part size %d: records %+v, want %+v", i, size, got, wantRecords)
			}
		}
	}
}

func BenchmarkTrackerFeed(b *testing.B) {
	frame := []byte(strings.Repeat("\x1b[38;2;200;200;200mhello world, this is a line of a frame\x1b[0m\r\n", 200))
	tr := NewTracker()
	b.SetBytes(int64(len(frame)))
	for b.Loop() {
		tr.Feed(frame)
	}
}
