package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

// gitFixture makes git calls run this test binary in the given role instead of git.
func gitFixture(t *testing.T, args ...string) {
	t.Helper()
	old := gitCommand
	t.Cleanup(func() { gitCommand = old })
	gitCommand = func(ctx context.Context, _ string, _ ...string) *exec.Cmd {
		return exec.CommandContext(ctx, os.Args[0], append([]string{"-test.run=^TestGitProcessFixture$", "--"}, args...)...)
	}
}

// cancellableGit returns a function that interrupts the running git call.
func cancellableGit(t *testing.T) context.CancelFunc {
	t.Helper()
	old := gitNotifyContext
	t.Cleanup(func() { gitNotifyContext = old })
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	gitNotifyContext = func(context.Context, ...os.Signal) (context.Context, context.CancelFunc) {
		return ctx, func() {}
	}
	return cancel
}

// openFixture waits for the process whose id is written to file and opens it while it runs.
func openFixture(t *testing.T, file string) windows.Handle {
	t.Helper()
	for deadline := time.Now().Add(20 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		data, err := os.ReadFile(file)
		if err != nil {
			continue
		}
		pid, err := strconv.ParseUint(string(data), 10, 32)
		if err != nil {
			t.Fatalf("process id %q: %v", data, err)
		}
		// No right to end it: a process id alone does not prove which process this is.
		h, err := windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(pid))
		if err != nil {
			t.Fatalf("open process %d: %v", pid, err)
		}
		t.Cleanup(func() {
			// The leaf watches for this file, so one that a failure left behind ends itself.
			if err := os.WriteFile(filepath.Join(filepath.Dir(file), "stop"), nil, 0o600); err != nil {
				t.Error(err)
			}
			if running(t, h, 10*time.Second) {
				t.Errorf("process %d is left behind", pid)
			}
			windows.CloseHandle(h)
		})
		if !running(t, h, 0) {
			t.Fatalf("process %d ended before git was stopped", pid)
		}
		return h
	}
	t.Fatalf("no process wrote %s", file)
	return 0
}

// running reports whether the process still runs after waiting up to the given time for its end.
func running(t *testing.T, h windows.Handle, wait time.Duration) bool {
	t.Helper()
	status, err := windows.WaitForSingleObject(h, uint32(wait.Milliseconds()))
	if err != nil {
		t.Fatal(err)
	}
	return status == uint32(windows.WAIT_TIMEOUT)
}

func TestGitStopEndsLauncherChildren(t *testing.T) {
	for _, tc := range []struct{ name, role, want string }{
		{"interrupted", "launcher", "interrupted"},
		{"timed out", "launcher", "timed out"},
		{"first dirty record", "launcher-dirty", ""},
		{"launcher already gone", "launcher-exits", "WaitDelay"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			gitFixture(t, tc.role, dir)
			cancel := cancellableGit(t)
			if tc.name == "timed out" {
				old := gitTimeout
				gitTimeout = 5 * time.Second
				t.Cleanup(func() { gitTimeout = old })
			}
			type result struct {
				out string
				err error
			}
			done := make(chan result, 1)
			go func() {
				out, err := gitExecute(dir, nil, tc.role == "launcher-dirty", "status")
				done <- result{out, err}
			}()
			leaf := openFixture(t, filepath.Join(dir, "leaf"))
			if err := os.WriteFile(filepath.Join(dir, "go"), nil, 0o600); err != nil {
				t.Fatal(err)
			}
			if tc.name == "interrupted" {
				cancel()
			}
			got := <-done
			switch {
			case tc.want == "" && (got.err != nil || got.out != "dirty"):
				t.Fatalf("dirty probe = %q, %v", got.out, got.err)
			case tc.want != "" && (got.err == nil || !strings.Contains(got.err.Error(), tc.want)):
				t.Fatalf("error = %v, want %q", got.err, tc.want)
			}
			if running(t, leaf, 5*time.Second) {
				t.Fatal("a process git's launcher started outlived the git call")
			}
		})
	}
}

// A killed adamap leaves no git behind, also when adamap itself runs inside a job.
func TestGitEndsWithKilledAdamap(t *testing.T) {
	dir := t.TempDir()
	cmd := exec.Command(os.Args[0], "-test.run=^TestGitProcessFixture$", "--", "adamap-in-job", dir)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	leaf := openFixture(t, filepath.Join(dir, "leaf"))
	if err := cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	cmd.Wait()
	if running(t, leaf, 5*time.Second) {
		t.Fatal("git's child outlived a killed adamap")
	}
}

// Git runs nothing before it is in its job, and a stop in that window still ends it.
func TestGitStopBeforeJob(t *testing.T) {
	dir := t.TempDir()
	gitFixture(t, "launcher", dir)
	cancel := cancellableGit(t)
	old := assignGitJob
	t.Cleanup(func() { assignGitJob = old })
	assignGitJob = func(job, process windows.Handle) error {
		time.Sleep(time.Second)
		if _, err := os.Stat(filepath.Join(dir, "leaf")); !os.IsNotExist(err) {
			t.Errorf("git ran before it was in its job: %v", err)
		}
		cancel()
		if running(t, process, 5*time.Second) {
			t.Error("the stop did not reach the suspended process")
		}
		return old(job, process)
	}
	if _, err := gitOutput(dir, "status"); !errors.Is(err, context.Canceled) {
		t.Fatalf("error = %v, want an interruption", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "leaf")); !os.IsNotExist(err) {
		t.Fatalf("git ran after the stop: %v", err)
	}
}

// Where Windows refuses the job, git still answers and a failed call says what it could not reach.
func TestGitWithoutJob(t *testing.T) {
	refusals := map[string]func(){
		"creation": func() {
			createGitJob = func(*windows.SecurityAttributes, *uint16) (windows.Handle, error) {
				return 0, windows.ERROR_ACCESS_DENIED
			}
		},
		"assignment": func() {
			assignGitJob = func(windows.Handle, windows.Handle) error { return windows.ERROR_ACCESS_DENIED }
		},
	}
	for refused, refuse := range refusals {
		t.Run(refused, func(t *testing.T) {
			oldCreate, oldAssign := createGitJob, assignGitJob
			t.Cleanup(func() { createGitJob, assignGitJob = oldCreate, oldAssign })
			refuse()
			gitFixture(t, "exit", "7")
			_, err := gitOutput(t.TempDir(), "status")
			var exit *exec.ExitError
			if !errors.As(err, &exit) || exit.ExitCode() != 7 {
				t.Fatalf("error = %v, want exit status 7", err)
			}
			for _, tc := range []struct {
				name, role string
				want       error
				message    string
			}{
				{"interrupted", "launcher", context.Canceled, ""},
				{"launcher already gone", "launcher-exits", exec.ErrWaitDelay, "a diagnostic"},
			} {
				t.Run(tc.name, func(t *testing.T) {
					dir := t.TempDir()
					gitFixture(t, tc.role, dir)
					cancel := cancellableGit(t)
					done := make(chan error, 1)
					go func() {
						_, err := gitOutput(dir, "status")
						done <- err
					}()
					leaf := openFixture(t, filepath.Join(dir, "leaf"))
					if tc.role == "launcher" {
						cancel()
					} else if err := os.WriteFile(filepath.Join(dir, "go"), nil, 0o600); err != nil {
						t.Fatal(err)
					}
					if err := <-done; !errors.Is(err, tc.want) || !strings.Contains(err.Error(), "may still run") ||
						!strings.Contains(err.Error(), tc.message) {
						t.Fatalf("error = %v, want %v naming the processes left and %q", err, tc.want, tc.message)
					}
					if !running(t, leaf, 0) {
						t.Fatal("the fixture's leaf ended, so this test shows nothing")
					}
				})
			}
		})
	}
}

func TestGitThatCannotResume(t *testing.T) {
	oldAssign, oldResume := assignGitJob, resumeGit
	t.Cleanup(func() { assignGitJob, resumeGit = oldAssign, oldResume })
	resumeGit = func(windows.Handle) error { return windows.ERROR_ACCESS_DENIED }
	var process windows.Handle
	assignGitJob = func(job, h windows.Handle) error {
		self := windows.CurrentProcess()
		if err := windows.DuplicateHandle(self, h, self, &process, windows.SYNCHRONIZE, false, 0); err != nil {
			t.Error(err)
		}
		return oldAssign(job, h)
	}
	gitFixture(t, "exit", "0")
	if _, err := gitOutput(t.TempDir(), "status"); !errors.Is(err, windows.ERROR_ACCESS_DENIED) ||
		!strings.Contains(err.Error(), "cannot resume") {
		t.Fatalf("error = %v, want the refused resume", err)
	}
	defer windows.CloseHandle(process)
	if running(t, process, 0) {
		t.Fatal("the suspended git was left behind")
	}
}

func TestGitPassesDirectoryAndArguments(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "with a space")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	git(t, dir, "init", "-q")
	out, err := gitOutput(dir, "rev-parse", "--git-path", `an argument with a " quote`)
	if want := `.git/an argument with a " quote`; err != nil || out != want {
		t.Fatalf("git printed %q, error %v; want %q", out, err, want)
	}
}

func TestGitKeepsOutputAndExitStatus(t *testing.T) {
	big := strings.Repeat("x", 1<<20)
	dir := t.TempDir()
	gitFixture(t, "print", "0")
	out, err := gitOutput(dir, "status")
	if want := big; err != nil || out != want {
		t.Fatalf("output of %d bytes, error %v; want %d bytes", len(out), err, len(want))
	}
	gitFixture(t, "print", "128")
	if _, err := gitOutput(dir, "status"); err == nil || !strings.Contains(err.Error(), big) {
		t.Fatalf("a failure lost git's stderr: %.80v", err)
	}
	for _, code := range []int{1, 7, 128} {
		gitFixture(t, "exit", strconv.Itoa(code))
		_, err := gitOutput(dir, "status")
		var exit *exec.ExitError
		if !errors.As(err, &exit) || exit.ExitCode() != code {
			t.Fatalf("error = %v, want exit status %d", err, code)
		}
	}
}

// TestGitProcessFixture is the process the tests above start; it does nothing in a plain test run.
func TestGitProcessFixture(t *testing.T) {
	at := 0
	for i, arg := range os.Args {
		if arg == "--" {
			at = i + 1
			break
		}
	}
	if at == 0 || at >= len(os.Args) {
		return
	}
	args := os.Args[at:]
	switch args[0] {
	case "launcher", "launcher-dirty", "launcher-exits":
		dir := args[1]
		leaf := exec.Command(os.Args[0], "-test.run=^TestGitProcessFixture$", "--", "leaf", dir)
		leaf.Stdout, leaf.Stderr = os.Stdout, os.Stderr
		if err := leaf.Start(); err != nil {
			t.Fatal(err)
		}
		tmp := filepath.Join(dir, "leaf.tmp")
		if err := os.WriteFile(tmp, []byte(strconv.Itoa(leaf.Process.Pid)), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(tmp, filepath.Join(dir, "leaf")); err != nil {
			t.Fatal(err)
		}
		if args[0] != "launcher" {
			for {
				if _, err := os.Stat(filepath.Join(dir, "go")); err == nil {
					break
				}
				time.Sleep(10 * time.Millisecond)
			}
		}
		if args[0] == "launcher-exits" {
			fmt.Fprint(os.Stderr, "a diagnostic")
			os.Exit(0)
		}
		if args[0] == "launcher-dirty" {
			fmt.Print("?? a.txt\x00")
		}
		leaf.Wait()
	case "leaf":
		for end := time.Now().Add(time.Minute); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
			if _, err := os.Stat(filepath.Join(args[1], "stop")); err == nil {
				return
			}
		}
	case "print":
		code, err := strconv.Atoi(args[1])
		if err != nil {
			t.Fatal(err)
		}
		big := bytes.Repeat([]byte("x"), 1<<20)
		os.Stdout.Write(big)
		os.Stderr.Write(big)
		os.Exit(code)
	case "exit":
		code, err := strconv.Atoi(args[1])
		if err != nil {
			t.Fatal(err)
		}
		os.Exit(code)
	case "adamap-in-job":
		// An outer job without limits: git's own job has to nest in it and still end git.
		outer, err := windows.CreateJobObject(nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		if err := windows.AssignProcessToJobObject(outer, windows.CurrentProcess()); err != nil {
			t.Fatal(err)
		}
		gitFixture(t, "launcher", args[1])
		gitOutput(args[1], "status")
	}
}
