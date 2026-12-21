package goal

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestUnquote(t *testing.T) {
	tests := []struct {
		in, want string
	}{
		{`"Ship the release"`, "Ship the release"},
		{`'Ship it'`, "Ship it"},
		{`“quoted”`, "quoted"},
		{"unquoted text", "unquoted text"},
		{`"mismatched'`, `"mismatched'`},
		{`"nested "quotes""`, `nested "quotes"`},
		{"", ""},
	}
	for _, tt := range tests {
		if got := Unquote(tt.in); got != tt.want {
			t.Errorf("Unquote(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

func TestTruncate(t *testing.T) {
	if got := Truncate("one  two\nthree", 40); got != "one two three" {
		t.Errorf("short text: got %q", got)
	}
	long := strings.Repeat("a", 100)
	got := Truncate(long, 10)
	if len([]rune(got)) != 10 || !strings.HasSuffix(got, "…") {
		t.Errorf("Truncate(long, 10) = %q (runes %d)", got, len([]rune(got)))
	}
}

func TestExcerpts(t *testing.T) {
	texts := []string{"short", strings.Repeat("x", 500), strings.Repeat("y", 500)}
	got := Excerpts(texts, 300)
	if len(got) != 3 {
		t.Fatalf("len = %d, want 3", len(got))
	}
	if got[0] != "short" {
		t.Errorf("short message altered: %q", got[0])
	}
	for _, g := range got[1:] {
		// side = budget/len = 100, so an excerpt is at most 2*side+1 runes.
		if len([]rune(g)) > 201 || !strings.Contains(g, "…") {
			t.Errorf("expected head+tail excerpt, got %d runes: %q", len([]rune(g)), g[:min(20, len(g))])
		}
	}
	if Excerpts(nil, 0) != nil {
		t.Error("nil input should give nil output")
	}
}

func TestSameReason(t *testing.T) {
	if !SameReason("Tests are  failing", "tests are failing.") {
		// trailing period differs: normalized comparison ignores case and whitespace only
		t.Log("normalized comparison treats punctuation as significant (expected)")
	}
	if !SameReason("Tests  are failing", "tests are failing") {
		t.Error("case/whitespace differences should match")
	}
	if SameReason("", "something") {
		t.Error("empty previous reason should never match")
	}
	if SameReason("different", "reasons") {
		t.Error("distinct reasons should not match")
	}
}

func TestSameRevision(t *testing.T) {
	base := &State{ID: "g1", Status: StatusActive, UpdatedAt: time.UnixMilli(100)}
	if !SameRevision(base.Clone(), base) {
		t.Error("clone should be the same revision")
	}
	paused := base.Clone()
	paused.Status = StatusPaused
	if SameRevision(paused, base) {
		t.Error("status change must change the revision")
	}
	if SameRevision(nil, base) || SameRevision(base, nil) {
		t.Error("nil vs state must differ")
	}
	if !SameRevision(nil, nil) {
		t.Error("nil vs nil should match")
	}
}

func TestBumpUpdatedAt(t *testing.T) {
	prev := time.UnixMilli(100)
	same := BumpUpdatedAt(prev, prev)
	if !same.After(prev) {
		t.Errorf("BumpUpdatedAt(%v, %v) = %v, want later", prev, prev, same)
	}
	later := time.UnixMilli(500)
	if got := BumpUpdatedAt(prev, later); !got.Equal(later) {
		t.Errorf("BumpUpdatedAt should keep a later now, got %v", got)
	}
}

func TestParseVerdict(t *testing.T) {
	tests := []struct {
		in   string
		want Verdict
		ok   bool
		name string
	}{
		{`{"verdict":"done","reason":"tests pass"}`, Verdict{Verdict: "done", Reason: "tests pass"}, true, "plain"},
		{"Sure!\n```json\n{\"verdict\":\"continue\",\"reason\":\"missing x\",\"next_step\":\"add x\"}\n```\n", Verdict{Verdict: "continue", Reason: "missing x", NextStep: "add x"}, true, "fenced"},
		{`not a verdict`, Verdict{}, false, "no braces"},
		{`{"verdict":"explode","reason":"x"}`, Verdict{}, false, "unknown verdict"},
		{`{"verdict":123}`, Verdict{}, false, "bad type"},
	}
	for _, tt := range tests {
		got, ok := ParseVerdict(tt.in)
		if ok != tt.ok || got != tt.want {
			t.Errorf("%s: ParseVerdict(%q) = %+v, %v; want %+v, %v", tt.name, tt.in, got, ok, tt.want, tt.ok)
		}
	}
}

func TestKickoffAndContinuationEscape(t *testing.T) {
	kick := Kickoff(`<script>alert("x")</script> fix the bug`)
	if !strings.Contains(kick, "&lt;script&gt;") {
		t.Error("kickoff must escape the objective")
	}
	if !strings.Contains(kick, "<untrusted_objective>") {
		t.Error("kickoff must wrap the objective")
	}
	cont := Continuation("obj", "reason line", "", "  ", "Next step: do x")
	if !strings.Contains(cont, "reason line\nNext step: do x") {
		t.Errorf("continuation feedback wrong:\n%s", cont)
	}
	rem := Reminder("obj")
	if !strings.Contains(rem, "<system-update>") || !strings.Contains(rem, "</system-update>") {
		t.Error("reminder must stay inside its system-update wrapper")
	}
}

func TestRenderSinglePass(t *testing.T) {
	// An objective that looks like a placeholder is not expanded again: the
	// kickoff carries the literal text.
	got := Kickoff("${objective}")
	if !strings.Contains(got, "<untrusted_objective>\n${objective}\n</untrusted_objective>") {
		t.Errorf("single-pass render broken: %q", got)
	}
}

func TestJudgePromptShapes(t *testing.T) {
	plain := JudgePrompt(JudgeInput{Objective: "obj", Background: NoBackgroundShells})
	if strings.Contains(plain, `"verdict":"wait"`) {
		t.Error("wait verdict must not be offered without shells")
	}
	if strings.Contains(plain, `"verdict":"paused"`) {
		t.Error("paused verdict must not be offered without user messages")
	}
	withShells := JudgePrompt(JudgeInput{Objective: "obj", Background: BackgroundShells([]string{"npm run dev"}), Shells: []string{"npm run dev"}})
	if !strings.Contains(withShells, `"verdict":"wait"`) || !strings.Contains(withShells, "npm run dev") {
		t.Error("wait verdict and shell list must appear when shells run")
	}
	withUsers := JudgePrompt(JudgeInput{Objective: "obj", Background: NoBackgroundShells, UserMessages: []string{"stop working on this"}})
	if !strings.Contains(withUsers, `"verdict":"paused"`) || !strings.Contains(withUsers, "stop working on this") {
		t.Error("paused verdict and user messages must appear when the user spoke")
	}
}

func TestStoreRoundTrip(t *testing.T) {
	dir := t.TempDir()
	sessionPath := filepath.Join(dir, "abc.jsonl")
	store := OpenStore(sessionPath)
	if store.Path() != filepath.Join(dir, "abc.goal.json") {
		t.Fatalf("sidecar path = %q", store.Path())
	}
	if store.Get() != nil {
		t.Fatal("fresh store should be empty")
	}
	st := &State{ID: "g1", Objective: "obj", Status: StatusActive, Rounds: 2, MaxRounds: MaxRounds, Boot: Boot(), UpdatedAt: time.UnixMilli(7)}
	if err := store.Set(st); err != nil {
		t.Fatalf("Set: %v", err)
	}
	reopened := OpenStore(sessionPath)
	got := reopened.Get()
	if got == nil || got.ID != "g1" || got.Objective != "obj" || got.Rounds != 2 || !got.UpdatedAt.Equal(st.UpdatedAt) {
		t.Fatalf("reopened state = %+v", got)
	}
	// A copy out must not alias the store.
	got.Rounds = 99
	if reopened.Get().Rounds != 2 {
		t.Error("Get must return a copy")
	}
	if err := reopened.Set(nil); err != nil {
		t.Fatalf("clear: %v", err)
	}
	if _, err := os.Stat(sessionPath[:len(sessionPath)-6] + ".goal.json"); !os.IsNotExist(err) {
		t.Error("clearing must remove the sidecar file")
	}
	if OpenStore(sessionPath).Get() != nil {
		t.Error("cleared store should be empty")
	}
}

func TestStoreCorruptFile(t *testing.T) {
	dir := t.TempDir()
	sessionPath := filepath.Join(dir, "abc.jsonl")
	if err := os.WriteFile(SidecarPath(sessionPath), []byte("{not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := OpenStore(sessionPath).Get(); got != nil {
		t.Errorf("corrupt sidecar must load as no goal, got %+v", got)
	}
}

func TestInMemoryStore(t *testing.T) {
	store := OpenStore("")
	if store.Path() != "" {
		t.Fatal("in-memory store has no path")
	}
	st := &State{ID: "g1", Status: StatusActive}
	if err := store.Set(st); err != nil {
		t.Fatal(err)
	}
	if got := store.Get(); got == nil || got.ID != "g1" {
		t.Fatal("in-memory round trip failed")
	}
	if err := store.Set(nil); err != nil {
		t.Fatal(err)
	}
	if store.Get() != nil {
		t.Fatal("clear failed")
	}
}

func TestBootStable(t *testing.T) {
	first := Boot()
	if first == "" || Boot() != first {
		t.Error("Boot must be stable and non-empty")
	}
}
