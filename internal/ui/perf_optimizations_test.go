package ui

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mark3labs/kit/internal/ui/render"
	"github.com/mark3labs/kit/internal/ui/style"
)

func TestStreamingReasoningMatchesFullRender(t *testing.T) {
	ty := createTypography(style.GetTheme())
	chunks := []string{
		"  \nFirst paragraph of reasoning that is long enough to wrap across lines when rendered at a narrow width.",
		"\n\nSecond paragraph with more thoughts",
		" continuing on the same line.\nThird line",
		" finished.\n",
	}

	var sr render.StreamingReasoning
	var acc strings.Builder
	for _, chunk := range chunks {
		acc.WriteString(chunk)
		got := sr.Render(acc.String(), 60, ty)
		want := render.ReasoningContent(acc.String(), 60, ty)
		if stripBlockAnsi(got) != stripBlockAnsi(want) {
			t.Fatalf("incremental reasoning mismatch:\ngot:\n%q\nwant:\n%q", stripBlockAnsi(got), stripBlockAnsi(want))
		}
	}
}

func TestStreamingReasoningANSI(t *testing.T) {
	ty := createTypography(style.GetTheme())
	var sr render.StreamingReasoning
	body := "\x1b[31mA\nB\x1b[0m"
	if got, want := sr.Render(body, 60, ty), render.ReasoningContent(body, 60, ty); got != want {
		t.Fatalf("render(%q) = %q, want %q", body, got, want)
	}
}

func TestStreamingReasoningCRLF(t *testing.T) {
	ty := createTypography(style.GetTheme())
	var sr render.StreamingReasoning
	for _, content := range []string{"A\r\nB", "A\r\nB\r\n", "A\r\nB\r\nC"} {
		got := sr.Render(content, 60, ty)
		want := render.ReasoningContent(strings.ReplaceAll(content, "\r\n", "\n"), 60, ty)
		if stripBlockAnsi(got) != stripBlockAnsi(want) {
			t.Fatalf("render(%q) = %q, want %q", content, got, want)
		}
	}
}

func TestFileListCacheStaleRefresh(t *testing.T) {
	c := fileListCacheState{generation: 2, refreshing: true, entries: []FileSuggestion{{RelPath: "cached"}}}
	c.finishRefresh(1, nil)
	if !c.refreshing || len(c.entries) != 1 || c.entries[0].RelPath != "cached" || !c.expireAt.IsZero() {
		t.Fatal("stale refresh changed the active cache")
	}
	c.finishRefresh(2, []FileSuggestion{{RelPath: "fresh"}})
	if c.refreshing || len(c.entries) != 1 || c.entries[0].RelPath != "fresh" || c.expireAt.IsZero() {
		t.Fatal("active refresh did not update the cache")
	}
}

func TestStreamingMessageItemReasoningCachesWithinDurationTick(t *testing.T) {
	item := NewStreamingMessageItem("r1", "reasoning", "test-model")
	item.finalDuration = 5 * time.Second
	item.AppendChunk("Thinking step 1\nThinking step 2\n")

	first := item.Render(80)
	second := item.Render(80)
	if first == "" {
		t.Fatal("expected non-empty reasoning render")
	}
	if first != second {
		t.Fatal("expected identical render within same duration bucket")
	}
	if item.cachedRender == "" {
		t.Fatal("expected streaming reasoning render to populate cachedRender")
	}
}

func TestFuzzyCharacterMatchZeroAllocsAndUnicode(t *testing.T) {
	cases := []struct {
		query, target string
		wantPositive  bool
	}{
		{"abc", "a_b_c", true},
		{"abc", "ab", false},
		{"main", "cmd/kit/main.go", true},
		{"日本語", "path/日_本_語.txt", true},
		{"日x語", "path/日_本_語.txt", false},
		{"", "anything", true},
	}

	for _, tc := range cases {
		got := fuzzyCharacterMatch(tc.query, tc.target)
		if (got > 0) != tc.wantPositive {
			t.Errorf("fuzzyCharacterMatch(%q, %q) = %d, wantPositive=%v", tc.query, tc.target, got, tc.wantPositive)
		}
	}

	allocs := testing.AllocsPerRun(100, func() {
		_ = fuzzyCharacterMatch("mitem", "internal/ui/message_items.go")
	})
	if allocs != 0 {
		t.Errorf("fuzzyCharacterMatch allocs = %v, want 0", allocs)
	}
}

func TestGetFileSuggestionsGitSinglePassAndImmutableCache(t *testing.T) {
	for _, key := range []string{"GIT_DIR", "GIT_WORK_TREE", "GIT_COMMON_DIR", "GIT_INDEX_FILE", "GIT_OBJECT_DIRECTORY", "GIT_ALTERNATE_OBJECT_DIRECTORIES"} {
		t.Setenv(key, "") // Restore the original value after the test.
		if err := os.Unsetenv(key); err != nil {
			t.Fatal(err)
		}
	}
	dir := t.TempDir()
	cmd := exec.Command("git", "init", "-q")
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Skipf("git init unavailable: %v (%s)", err, out)
	}

	if err := os.MkdirAll(filepath.Join(dir, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "tracked.go"), []byte("package p\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "sub", "untracked.go"), []byte("package sub\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	add := exec.Command("git", "add", "tracked.go")
	add.Dir = dir
	if out, err := add.CombinedOutput(); err != nil {
		t.Fatalf("git add: %v (%s)", err, out)
	}

	got := GetFileSuggestions("", dir)
	if len(got) == 0 {
		t.Fatal("expected suggestions from git repo")
	}

	// Mutating returned slice must not corrupt cached entries.
	got[0].RelPath = "mutated"
	got2 := GetFileSuggestions("tracked", dir)
	foundTracked := false
	for _, s := range got2 {
		if s.RelPath == "tracked.go" {
			foundTracked = true
		}
		if s.RelPath == "mutated" {
			t.Fatal("mutation leaked into fileListCache")
		}
	}
	if !foundTracked {
		t.Fatalf("expected tracked.go in suggestions, got %+v", got2)
	}

	// Untracked file in subdirectory must also appear via --others.
	gotSub := GetFileSuggestions("sub/un", dir)
	foundUntracked := false
	for _, s := range gotSub {
		if s.RelPath == "sub/untracked.go" {
			foundUntracked = true
		}
	}
	if !foundUntracked {
		t.Fatalf("expected sub/untracked.go in suggestions, got %+v", gotSub)
	}
}

func BenchmarkStreamingReasoningIncremental(b *testing.B) {
	ty := createTypography(style.GetTheme())
	base := strings.Repeat("Analyzing the call graph and verifying invariants across packages.\n", 150)
	b.ReportAllocs()
	for b.Loop() {
		var sr render.StreamingReasoning
		_ = sr.Render(base, 100, ty)
		_ = sr.Render(base+"One more short line of thought.", 100, ty)
	}
}

func BenchmarkFuzzyCharacterMatch(b *testing.B) {
	b.ReportAllocs()
	for b.Loop() {
		_ = fuzzyCharacterMatch("mitem", "internal/ui/message_items.go")
	}
}
