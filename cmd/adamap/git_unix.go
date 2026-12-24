//go:build unix

package main

import (
	"errors"
	"os"
	"os/exec"
	"syscall"
)

func gitTerminationSignals() []os.Signal {
	return []os.Signal{syscall.SIGTERM}
}

// runGit runs cmd in its own process group; contained says that a stop ends git's children too.
func runGit(cmd *exec.Cmd) (contained bool, err error) {
	// A git child can inherit the pipes or block on input after git itself is killed.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		if errors.Is(err, syscall.ESRCH) {
			return os.ErrProcessDone
		}
		return err
	}
	return true, cmd.Run()
}
