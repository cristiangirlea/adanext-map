package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

func gitTerminationSignals() []os.Signal { return nil }

// The seams tests use to refuse or delay a step.
var (
	createGitJob = windows.CreateJobObject
	assignGitJob = windows.AssignProcessToJobObject
	resumeGit    = resumeProcess
)

var ntResumeProcess = windows.NewLazySystemDLL("ntdll.dll").NewProc("NtResumeProcess")

// runGit runs cmd in a job object that ends with the call, since a Git launcher starts the real git
// as a child. contained is false when Windows refused the job: then only the launcher is stopped.
func runGit(cmd *exec.Cmd) (contained bool, err error) {
	job, err := newGitJob()
	if err != nil {
		return false, cmd.Run()
	}
	// Closing the last handle ends what still runs in the job, also when adamap itself is killed.
	defer windows.CloseHandle(job)
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	// Suspended until it is in the job, or the launcher could start git outside it.
	cmd.SysProcAttr.CreationFlags |= windows.CREATE_SUSPENDED
	cmd.Cancel = func() error {
		// Cancel runs once, maybe before the assignment, when ending the job would end nothing.
		err := cmd.Process.Kill()
		windows.TerminateJobObject(job, 1)
		return err
	}
	if err := cmd.Start(); err != nil {
		return true, err
	}
	var assignErr, resumeErr error
	err = cmd.Process.WithHandle(func(h uintptr) {
		assignErr = assignGitJob(job, windows.Handle(h))
		resumeErr = resumeGit(windows.Handle(h))
	})
	if err := errors.Join(err, resumeErr); err != nil {
		cmd.Process.Kill()
		cmd.Wait()
		return true, fmt.Errorf("cannot resume the process: %w", err)
	}
	return assignErr == nil, cmd.Wait()
}

// newGitJob makes a job whose processes end when its last handle closes.
func newGitJob() (windows.Handle, error) {
	job, err := createGitJob(nil, nil)
	if err != nil {
		return 0, err
	}
	var limits windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	limits.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	if _, err := windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&limits)), uint32(unsafe.Sizeof(limits))); err != nil {
		windows.CloseHandle(job)
		return 0, err
	}
	return job, nil
}

// resumeProcess resumes a process started suspended. os/exec keeps no thread handle, and finding the
// thread means listing every thread of the machine, which can take longer than git itself.
func resumeProcess(process windows.Handle) error {
	if err := ntResumeProcess.Find(); err != nil {
		return err
	}
	if status, _, _ := ntResumeProcess.Call(uintptr(process)); status != 0 {
		return windows.NTStatus(status)
	}
	return nil
}
