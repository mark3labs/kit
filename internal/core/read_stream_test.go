package core

import (
	"bufio"
	"strings"
	"testing"
)

func TestReadStreamLineCap(t *testing.T) {
	text := strings.Repeat("x\n", 2999) + "x"
	resp, err := formatReadStream(bufio.NewReader(strings.NewReader(text)), readArgs{Limit: 3000})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(resp.Content, "\n2000: x\n\n[showing lines 1-2000 of 3000 total. Use offset=2001 to continue reading]") {
		t.Error("expected the page to end at line 2000 and resume at line 2001")
	}
}

func TestReadStreamByteCap(t *testing.T) {
	line := strings.Repeat("x", 1000)
	text := strings.Repeat(line+"\n", 99) + line
	for _, tc := range []struct {
		name string
		args readArgs
		want string
	}{
		{"full file", readArgs{}, "50: " + line + "\n[truncated 50/100 lines, showing first 50 lines]\n[showing lines 1-50 of 100 total. Use offset=51 to continue reading]"},
		{"limited window", readArgs{Offset: 11, Limit: 60}, "60: " + line + "\n[truncated 10/60 lines, showing first 50 lines]\n[showing lines 11-60 of 100 total. Use offset=61 to continue reading]"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			resp, err := formatReadStream(bufio.NewReader(strings.NewReader(text)), tc.args)
			if err != nil {
				t.Fatal(err)
			}
			if !strings.HasSuffix(resp.Content, "\n"+tc.want) {
				t.Errorf("unexpected page ending: %q", resp.Content[len(resp.Content)-min(len(resp.Content), 150):])
			}
		})
	}
}
