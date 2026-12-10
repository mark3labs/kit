package core

import (
	"errors"
	"os/exec"
	"testing"
)

func TestBoundedCommandPreservesExitError(t *testing.T) {
	// Without a final newline, the reader must observe EOF before it can
	// detect the excess line. The child exits with both lines in the pipe.
	script := `printf 'one\ntwo'; exit 2`
	res := runCommandBoundedLines(t.Context(), "sh", "", []string{"-c", script}, 1, 100, 100)
	exitErr, ok := errors.AsType[*exec.ExitError](res.err)
	if !res.truncated || !ok || exitErr.ExitCode() != 2 {
		t.Fatalf("expected truncated output and exit status 2, got %+v", res)
	}
}
