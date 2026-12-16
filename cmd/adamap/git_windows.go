package main

import (
	"os"
	"os/exec"
)

func gitTerminationSignals() []os.Signal { return nil }

func configureGitProcess(cmd *exec.Cmd) {
	// CommandContext cancels the directly started process. A Git launcher may leave a child;
	// WaitDelay bounds the inherited pipe waits, not the child lifetime.
}
