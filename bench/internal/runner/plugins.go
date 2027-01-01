package runner

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"time"
)

const pluginListTimeout = time.Minute

// InstalledPlugins lists Claude Code's installed plugins with `claude plugin list --json`, run in
// env: those enabled in the user's settings, synced to the account, or loaded for the session.
func InstalledPlugins(ctx context.Context, env []string) ([]string, error) {
	ctx, cancel := context.WithTimeout(ctx, pluginListTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "claude", "plugin", "list", "--json")
	// A nil Env would hand the CLI this process's whole environment.
	cmd.Env = append([]string{}, env...)
	cmd.WaitDelay = time.Second
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("claude plugin list --json: %w: %s", err, strings.TrimSpace(errOut.String()))
	}
	return ParsePluginList(out.Bytes())
}

// ParsePluginList reads the ids from `claude plugin list --json`, a list of objects with an id each.
func ParsePluginList(data []byte) ([]string, error) {
	var list []struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(data, &list); err != nil {
		return nil, fmt.Errorf("reading the plugin list: %w", err)
	}
	ids := make([]string, 0, len(list))
	for i, p := range list {
		if p.ID == "" {
			return nil, fmt.Errorf("reading the plugin list: entry %d has no id", i)
		}
		ids = append(ids, p.ID)
	}
	return ids, nil
}

// WorkerSetup drops CLAUDE_CODE_PLUGIN_DIRS from environ, since plugins loaded from a directory
// would come back in every session, and, when a claude backend runs, lists the installed plugins
// so each cell can turn them off. A list that cannot be read stops the execution.
func WorkerSetup(ctx context.Context, claude bool, environ []string, list func(context.Context, []string) ([]string, error)) ([]string, []string, error) {
	env := workerEnv(environ)
	if !claude {
		return nil, env, nil
	}
	plugins, err := list(ctx, env)
	if err != nil {
		return nil, nil, errors.Join(errors.New("refusing to run: the installed plugins could not be listed, so they cannot be turned off in the workers"), err)
	}
	return plugins, env, nil
}

// workerEnv also drops every GIT_ variable: a git setting the caller's shell injects would change
// what the workers and the checks see. The result is never nil, which exec would read as "inherit all".
func workerEnv(environ []string) []string {
	env := make([]string, 0, len(environ))
	for _, kv := range environ {
		k, _, _ := strings.Cut(kv, "=")
		k = strings.ToUpper(k)
		if k == "CLAUDE_CODE_PLUGIN_DIRS" || strings.HasPrefix(k, "GIT_") {
			continue
		}
		env = append(env, kv)
	}
	return env
}
