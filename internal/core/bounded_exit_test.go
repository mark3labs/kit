package core

import (
	"errors"
	"os"
	"os/exec"
	"strconv"
	"testing"
	"time"
)

func TestBoundedCommandExit(t *testing.T) {
	const childMode = "KIT_TEST_BOUNDED_CHILD"
	switch os.Getenv(childMode) {
	case "cap":
		if _, err := os.Stdout.WriteString("one\ntwo\n"); err != nil {
			t.Fatal(err)
		}
		// Stay alive so the parent must terminate us to get a successful result.
		time.Sleep(10 * time.Second)
		os.Exit(3)
	case "1", "2":
		// Without a final newline the reader needs EOF to detect the excess line.
		if _, err := os.Stdout.WriteString("one\ntwo"); err != nil {
			t.Fatal(err)
		}
		code, err := strconv.Atoi(os.Getenv(childMode))
		if err != nil {
			t.Fatal(err)
		}
		os.Exit(code)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		mode string
		code int
	}{{"cap", 0}, {"1", 1}, {"2", 2}} {
		t.Run(tc.mode, func(t *testing.T) {
			t.Setenv(childMode, tc.mode)
			res := runCommandBoundedLines(t.Context(), exe, "", []string{"-test.run=^TestBoundedCommandExit$"}, 1, 100, 100)
			if !res.truncated || res.content != "one" {
				t.Fatalf("expected one retained line, got %+v", res)
			}
			if tc.code == 0 {
				if res.err != nil {
					t.Fatal(res.err)
				}
				return
			}
			if err, ok := errors.AsType[*exec.ExitError](res.err); !ok || err.ExitCode() != tc.code {
				t.Fatalf("expected exit code %d, got %v", tc.code, res.err)
			}
		})
	}
}
