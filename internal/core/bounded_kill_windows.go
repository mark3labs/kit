package core

import (
	"os"
	"os/exec"
	"syscall"
)

// Process.Kill uses exit code 1, which is also a normal search tool exit code.
// Use an application-specific code for termination at the output cap instead.
const outputCapExitCode = 0x20004B54

func killAtOutputCap(p *os.Process) bool {
	var terminated bool
	err := p.WithHandle(func(handle uintptr) {
		terminated = syscall.TerminateProcess(syscall.Handle(handle), outputCapExitCode) == nil
	})
	return err == nil && terminated
}

func isOutputCapExit(err *exec.ExitError) bool { return err.ExitCode() == outputCapExitCode }
