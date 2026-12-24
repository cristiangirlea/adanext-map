package runner

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/cristiangirlea/adanext-map/bench/internal/manifest"
)

const claudeVersionTimeout = 10 * time.Second

var claudeVersionLine = regexp.MustCompile(`^([0-9]+\.[0-9]+\.[0-9]+(?:[-+][0-9A-Za-z.+-]+)?) \(Claude Code\)$`)

// checkClaudeVersion rejects a stale version pin at startup and again before each queued cell.
func checkClaudeVersion(ctx context.Context, env []string, backend manifest.Backend, conditionEnv map[string]string) error {
	if backend.CLI != "claude" {
		return nil
	}
	probeEnv := append(append([]string{}, env...), envList(backend.Env, conditionEnv)...)
	res := runProcess(ctx, []string{"claude", "--version"}, "", probeEnv, "", claudeVersionTimeout)
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("refusing to run: could not read Claude CLI version: %w", err)
	}
	if res.err != nil {
		return fmt.Errorf("refusing to run: could not read Claude CLI version: %w", res.err)
	}
	if res.exit != 0 {
		return fmt.Errorf("refusing to run: claude --version failed (exit %d)", res.exit)
	}
	match := claudeVersionLine.FindStringSubmatch(strings.TrimSpace(string(res.stdout)))
	if match == nil {
		return fmt.Errorf("refusing to run: could not parse Claude CLI version for backend %q", backend.ID)
	}
	if match[1] != backend.Version {
		return fmt.Errorf("refusing to run: Claude CLI version does not match backend %q pin %q (got %q)", backend.ID, backend.Version, match[1])
	}
	return nil
}
