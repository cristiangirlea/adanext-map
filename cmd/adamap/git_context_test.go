package main

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"testing"
	"time"
)

func TestGitSignalCancelsCommandContext(t *testing.T) {
	oldNotify, oldCommand := gitNotifyContext, gitCommand
	defer func() { gitNotifyContext, gitCommand = oldNotify, oldCommand }()
	var commandContext context.Context
	var stopped bool
	gitNotifyContext = func(ctx context.Context, signals ...os.Signal) (context.Context, context.CancelFunc) {
		if len(signals) == 0 {
			t.Fatal("no interruption signal registered")
		}
		ctx, cancel := context.WithCancel(ctx)
		cancel() // Deliver the signal through the notification seam before git starts.
		return ctx, func() { stopped = true; cancel() }
	}
	gitCommand = func(ctx context.Context, _ string, _ ...string) *exec.Cmd {
		commandContext = ctx
		return exec.CommandContext(ctx, os.Args[0], "-test.run=^$")
	}
	_, err := gitOutput(t.TempDir(), "--version")
	if err == nil || commandContext.Err() != context.Canceled {
		t.Fatalf("git error = %v, context error = %v", err, commandContext.Err())
	}
	if !stopped {
		t.Fatal("signal notification was not stopped")
	}
}

func TestGitInterruptContextParentCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	child, stop := gitInterruptContext(ctx)
	defer stop()
	cancel()
	select {
	case <-child.Done():
	case <-time.After(time.Second):
		t.Fatal("git context ignored parent cancellation")
	}
}

func TestGitCancellationTakesPrecedenceOverExitStatus(t *testing.T) {
	oldNotify, oldCommand := gitNotifyContext, gitCommand
	defer func() { gitNotifyContext, gitCommand = oldNotify, oldCommand }()
	gitCommand = func(_ context.Context, _ string, _ ...string) *exec.Cmd {
		return exec.CommandContext(context.Background(), os.Args[0], "-test.run=^TestGitExitStatusHelper$", "--", "synthetic-exit-status")
	}
	for _, canceled := range []bool{false, true} {
		gitNotifyContext = func(ctx context.Context, _ ...os.Signal) (context.Context, context.CancelFunc) {
			ctx, cancel := context.WithCancel(ctx)
			if canceled {
				cancel()
			}
			return ctx, cancel
		}
		_, err := gitOutput(t.TempDir(), "--version")
		var exit *exec.ExitError
		if canceled {
			if !errors.Is(err, context.Canceled) || errors.As(err, &exit) {
				t.Fatalf("canceled command: got %v; want cancellation, not raw exit", err)
			}
		} else if !errors.As(err, &exit) || exit.ExitCode() != 1 {
			t.Fatalf("normal failure: got %v; want exit 1", err)
		}
		opts, err := filtersOff(t.TempDir())
		if canceled && !errors.Is(err, context.Canceled) {
			t.Fatalf("filter configuration check lost cancellation: %v", err)
		}
		if !canceled && (err != nil || len(opts) != 0) {
			t.Fatalf("unconfigured filters: got options %v, error %v", opts, err)
		}
	}
}

func TestGitExitStatusHelper(t *testing.T) {
	if os.Args[len(os.Args)-1] == "synthetic-exit-status" {
		os.Exit(1)
	}
}
