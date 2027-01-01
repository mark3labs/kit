package core

import (
	"context"
	"strings"
	"testing"
)

type stubRangeFS struct {
	content string
}

func (s *stubRangeFS) ReadTextFile(_ context.Context, _ string) (string, error) {
	return s.content, nil
}

func (s *stubRangeFS) WriteTextFile(_ context.Context, _, _ string) error {
	return nil
}

func (s *stubRangeFS) ReadTextFileRange(_ context.Context, _ string, line, limit int) (string, error) {
	if s.content == "" {
		return "", nil
	}
	rawLines := strings.SplitAfter(s.content, "\n")
	if rawLines[len(rawLines)-1] == "" {
		rawLines = rawLines[:len(rawLines)-1]
	}
	start := 0
	if line > 1 {
		start = line - 1
	}
	if start >= len(rawLines) {
		return "", nil
	}
	rawLines = rawLines[start:]
	if limit > 0 && len(rawLines) > limit {
		rawLines = rawLines[:limit]
	}
	return strings.Join(rawLines, ""), nil
}

func TestReadRangeFileSystem_BlankLookaheadAndTrailingNewlines(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name     string
		content  string
		offset   int
		limit    int
		wantHint bool
		wantBody string
	}{
		{
			name:     "blank lookahead line emits continuation hint",
			content:  "a\n\nb\n",
			offset:   1,
			limit:    1,
			wantHint: true,
			wantBody: "1: a\n",
		},
		{
			name:     "file ending in one newline with exact limit has no hint",
			content:  "a\nb\n",
			offset:   1,
			limit:    2,
			wantHint: false,
			wantBody: "1: a\n2: b\n",
		},
		{
			name:     "file ending in one newline with smaller limit emits hint",
			content:  "a\nb\n",
			offset:   1,
			limit:    1,
			wantHint: true,
			wantBody: "1: a\n",
		},
		{
			name:     "file ending in two newlines preserves trailing blank line as lookahead",
			content:  "a\nb\n\n",
			offset:   1,
			limit:    2,
			wantHint: true,
			wantBody: "1: a\n2: b\n",
		},
		{
			name:     "file ending in two newlines read whole shows blank line without hint",
			content:  "a\nb\n\n",
			offset:   1,
			limit:    3,
			wantHint: false,
			wantBody: "1: a\n2: b\n3: \n",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			fs := &stubRangeFS{content: tc.content}
			resp, ok, err := readFromFileSystem(t.Context(), fs, "/virtual.txt", readArgs{
				Path:   "/virtual.txt",
				Offset: tc.offset,
				Limit:  tc.limit,
			})
			if err != nil || !ok {
				t.Fatalf("readFromFileSystem() ok=%v err=%v", ok, err)
			}
			hasHint := strings.Contains(resp.Content, "Use offset=")
			if hasHint != tc.wantHint {
				t.Fatalf("hasHint=%v want=%v; content=%q", hasHint, tc.wantHint, resp.Content)
			}
			if !strings.HasPrefix(resp.Content, tc.wantBody) {
				t.Fatalf("content=%q want prefix %q", resp.Content, tc.wantBody)
			}
		})
	}
}
