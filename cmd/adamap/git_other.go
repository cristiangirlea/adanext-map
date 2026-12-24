//go:build !unix && !windows

package main

import (
	"os"
	"os/exec"
)

func gitTerminationSignals() []os.Signal { return nil }

// runGit runs cmd with CommandContext's own cancellation, which ends only the started process.
func runGit(cmd *exec.Cmd) (contained bool, err error) {
	return false, cmd.Run()
}
