package core

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"charm.land/fantasy"
)

func TestFormatReadStreamMatchesFormatReadText(t *testing.T) {
	cases := []struct {
		name string
		text string
		args readArgs
	}{
		{"empty", "", readArgs{}},
		{"empty_offset_past_end", "", readArgs{Offset: 2}},
		{"single_line_no_nl", "hello", readArgs{}},
		{"single_line_nl", "hello\n", readArgs{}},
		{"multi_line_no_nl", "a\nb\nc", readArgs{Limit: 2}},
		{"multi_line_nl", "a\nb\nc\n", readArgs{Limit: 2}},
		{"exact_limit_no_nl", "a\nb", readArgs{Limit: 2}},
		{"exact_limit_nl", "a\nb\n", readArgs{Limit: 2}},
		{"offset_and_limit", "1\n2\n3\n4\n5\n6\n", readArgs{Offset: 3, Limit: 2}},
		{"offset_at_last_line", "1\n2\n3", readArgs{Offset: 3, Limit: 5}},
		{"offset_past_end", "1\n2\n3", readArgs{Offset: 4}},
		{"long_line", strings.Repeat("x", defaultMaxLineLen+250) + "\nnext\n", readArgs{}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			want := formatReadText(tc.text, tc.args)
			got, err := formatReadStream(bufio.NewReader(strings.NewReader(tc.text)), tc.args)
			if err != nil {
				t.Fatalf("formatReadStream error: %v", err)
			}
			if got.Content != want.Content {
				t.Fatalf("content mismatch:\ngot:\n%q\nwant:\n%q", got.Content, want.Content)
			}
		})
	}
}

func TestGrepAndFindRespectLineAndLineLengthLimits(t *testing.T) {
	dir := t.TempDir()
	// Write 30 files each with 10 matching lines (300 total matches) plus a
	// very long matching line.
	for i := range 30 {
		var b strings.Builder
		for j := range 10 {
			fmt.Fprintf(&b, "needle file=%02d line=%02d %s\n", i, j, strings.Repeat("z", 20))
		}
		if i == 0 {
			fmt.Fprintf(&b, "needle long %s\n", strings.Repeat("a", grepMaxLineLen+300))
		}
		path := filepath.Join(dir, fmt.Sprintf("f%02d.txt", i))
		if err := os.WriteFile(path, []byte(b.String()), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	// Grep with limit=15 must stop at 15 lines and emit the truncation marker.
	grepIn, _ := json.Marshal(grepArgs{Pattern: "needle", Path: dir, Limit: 15})
	grepResp, err := NewGrepTool().Run(context.Background(), fantasy.ToolCall{
		ID:    "g1",
		Name:  "grep",
		Input: string(grepIn),
	})
	if err != nil {
		t.Fatalf("grep Run: %v", err)
	}
	if grepResp.IsError {
		t.Fatalf("grep error: %s", grepResp.Content)
	}
	if !strings.Contains(grepResp.Content, "[truncated: showing first 15 lines]") {
		t.Fatalf("expected truncation marker at 15 lines, got:\n%s", grepResp.Content)
	}
	lines := strings.Split(grepResp.Content, "\n")
	// 15 result lines + 1 truncation footer line.
	if len(lines) != 16 {
		t.Fatalf("expected 16 total lines (15 matches + footer), got %d", len(lines))
	}

	// Find with limit=5 must stop at 5 files.
	findIn, _ := json.Marshal(findArgs{Pattern: "*.txt", Path: dir, Limit: 5})
	findResp, err := NewFindTool().Run(context.Background(), fantasy.ToolCall{
		ID:    "f1",
		Name:  "find",
		Input: string(findIn),
	})
	if err != nil {
		t.Fatalf("find Run: %v", err)
	}
	if findResp.IsError {
		t.Fatalf("find error: %s", findResp.Content)
	}
	findLines := strings.Split(strings.TrimSpace(findResp.Content), "\n")
	// Either fd returns exactly 5 lines (--max-results 5), or find fallback
	// returns 5 lines + 1 truncation marker.
	if len(findLines) < 5 || len(findLines) > 6 {
		t.Fatalf("expected 5-6 lines from find(limit=5), got %d:\n%s", len(findLines), findResp.Content)
	}

	// Directly test findWithFind bounded streaming.
	fbResp, err := findWithFind(context.Background(), "*.txt", dir, 5)
	if err != nil {
		t.Fatalf("findWithFind: %v", err)
	}
	if !strings.Contains(fbResp.Content, "[truncated: showing first 5 lines]") {
		t.Fatalf("expected findWithFind truncation marker, got:\n%s", fbResp.Content)
	}
}
