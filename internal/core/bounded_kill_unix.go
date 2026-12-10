//go:build unix

package core

import (
	"os"
	"os/exec"
	"syscall"
)

func killAtOutputCap(p *os.Process) bool { return p.Kill() == nil }

func isOutputCapExit(err *exec.ExitError) bool {
	status, ok := err.Sys().(syscall.WaitStatus)
	return ok && status.Signal() == syscall.SIGKILL
}
