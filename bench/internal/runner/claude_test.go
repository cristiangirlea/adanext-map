package runner_test

import (
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/cristiangirlea/adanext-map/bench/internal/benchtest"
	"github.com/cristiangirlea/adanext-map/bench/internal/manifest"
	"github.com/cristiangirlea/adanext-map/bench/internal/record"
	"github.com/cristiangirlea/adanext-map/bench/internal/runner"
)

func cell(m *manifest.Manifest, condition string) runner.Cell {
	c := runner.Cell{Task: m.Tasks[0], Backend: m.Backends[0], Execution: m.Execution,
		Workspace: "/work/run/ws", StateDir: "/work/run/state", Attempt: 1}
	for _, x := range m.Conditions {
		if x.ID == condition {
			c.Condition = x
		}
	}
	c.Run = manifest.Run{ID: manifest.RunID(c.Task.ID, condition, c.Backend.ID, 1)}
	return c
}

func flag(argv []string, name string) string {
	i := slices.Index(argv, name)
	if i < 0 || i+1 >= len(argv) {
		return ""
	}
	return argv[i+1]
}

func TestClaudeCommandHoldsTheCellFixed(t *testing.T) {
	m := benchtest.Pilot()
	m.Backends[0].Settings = map[string]string{"alwaysThinkingEnabled": "false"}
	for _, cond := range []string{"none", "lsp", "adamap"} {
		inv, err := runner.Claude{}.Command(cell(m, cond))
		if err != nil {
			t.Fatal(err)
		}
		a := inv.Argv
		if a[0] != "claude" || !slices.Contains(a, "-p") || flag(a, "--output-format") != "stream-json" || !slices.Contains(a, "--verbose") {
			t.Fatalf("%s: argv %q", cond, a)
		}
		if flag(a, "--model") != "claude-sonnet-5-5" || flag(a, "--permission-mode") != "acceptEdits" || !slices.Contains(a, "--strict-mcp-config") {
			t.Fatalf("%s: argv %q", cond, a)
		}
		// The task repository's own .claude/settings.json (project and local) is never loaded: it
		// could carry an apiKeyHelper or an env block that bills.
		if flag(a, "--setting-sources") != "user" {
			t.Fatalf("%s: setting sources %q", cond, flag(a, "--setting-sources"))
		}
		if inv.Stdin != m.Tasks[0].Prompt || inv.Dir != "/work/run/ws" || inv.Timeout.Seconds() != 900 {
			t.Fatalf("%s: invocation %+v", cond, inv)
		}
		if strings.Contains(strings.Join(a, " "), m.Tasks[0].Prompt) {
			t.Fatalf("%s: the prompt is on the command line", cond)
		}
		allowed := strings.Split(flag(a, "--allowedTools"), ",")
		for _, tool := range m.Execution.Tools {
			if !slices.Contains(allowed, tool) {
				t.Fatalf("%s: %s not allowed: %q", cond, tool, allowed)
			}
		}
		denied := strings.Split(flag(a, "--disallowedTools"), ",")
		var mcp struct {
			MCPServers map[string]struct {
				Type, Command string
				Args          []string
			} `json:"mcpServers"`
		}
		if err := json.Unmarshal([]byte(inv.Files[flag(a, "--mcp-config")]), &mcp); err != nil {
			t.Fatalf("%s: mcp config %q: %v", cond, inv.Files, err)
		}
		var settings map[string]any
		if err := json.Unmarshal([]byte(inv.Files[flag(a, "--settings")]), &settings); err != nil || settings["alwaysThinkingEnabled"] != false {
			t.Fatalf("%s: settings %v %v", cond, settings, err)
		}
		switch cond {
		case "none":
			if !slices.Contains(denied, "LSP") || slices.Contains(allowed, "LSP") || len(mcp.MCPServers) != 0 {
				t.Fatalf("none: denied %q allowed %q servers %v", denied, allowed, mcp.MCPServers)
			}
		case "lsp":
			if !slices.Contains(allowed, "LSP") || len(mcp.MCPServers) != 0 {
				t.Fatalf("lsp: allowed %q", allowed)
			}
		case "adamap":
			s, ok := mcp.MCPServers["adamap"]
			if !ok || s.Type != "stdio" || s.Command != "adamap" || !slices.Equal(s.Args, []string{"mcp"}) || !slices.Contains(allowed, "mcp__adamap") {
				t.Fatalf("adamap: servers %+v allowed %q", mcp.MCPServers, allowed)
			}
		}
		for _, f := range inv.Files {
			if strings.Contains(f, "API_KEY") {
				t.Fatalf("%s: a config file names an API key", cond)
			}
		}
	}
	c := cell(m, "adamap")
	c.Injected = "the map"
	inv, _ := runner.Claude{}.Command(c)
	if flag(inv.Argv, "--append-system-prompt") != "the map" {
		t.Fatalf("injection: %q", inv.Argv)
	}
}

// A synthetic transcript in Claude Code's stream-json shape, written for this test.
const syntheticTranscript = `{"type":"system","subtype":"init","session_id":"s-1","model":"claude-sonnet-5-5"}
{"type":"assistant","message":{"content":[{"type":"tool_use","id":"r1","name":"Read","input":{"file_path":"a.go"}},{"type":"tool_use","id":"g1","name":"Grep","input":{"pattern":"x"}}],"usage":{"input_tokens":10,"cache_creation_input_tokens":100,"cache_read_input_tokens":0,"output_tokens":5}}}
{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"r1","content":"package a\n"},{"type":"tool_result","tool_use_id":"g1","content":"a.go:1"}]}}
{"type":"assistant","message":{"content":[{"type":"tool_use","id":"r2","name":"Read","input":{"file_path":"b.go"}}],"usage":{"input_tokens":12,"cache_creation_input_tokens":20,"cache_read_input_tokens":100,"output_tokens":6}}}
{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"r2","content":[{"type":"text","text":"package b"}]}]}}
{"type":"result","subtype":"success","is_error":false,"result":"pkg/a.go","session_id":"s-1","total_cost_usd":0.0123,"usage":{"input_tokens":22,"cache_creation_input_tokens":120,"cache_read_input_tokens":100,"output_tokens":11}}
`

func TestClaudeParseKeepsUsageSemanticsAndActivity(t *testing.T) {
	b := benchtest.Pilot().Backends[0]
	o := runner.Claude{}.Parse([]byte(syntheticTranscript), b)
	if o.Err != "" || o.Answer != "pkg/a.go" || o.SessionID != "s-1" {
		t.Fatalf("outcome %+v", o)
	}
	u := o.Usage
	if u.Source != record.Reported || u.Semantics != record.InputExcludesCache || *u.Input != 22 || *u.CacheCreation != 120 ||
		*u.CacheRead != 100 || *u.Output != 11 || u.Total != nil {
		t.Fatalf("usage %+v", u)
	}
	if p := u.Problems(record.InputExcludesCache); len(p) != 0 {
		t.Fatal(p)
	}
	// The last turn's context (12 + 20 + 100) is kept apart from the cumulative cache reads.
	if u.LastTurnContext == nil || *u.LastTurnContext != 132 {
		t.Fatalf("last turn context %v", u.LastTurnContext)
	}
	if o.Cost.Source != record.Reported || o.Cost.Kind != "api-equivalent" || *o.Cost.USD != 0.0123 || o.Cost.Model != b.Model {
		t.Fatalf("cost %+v", o.Cost)
	}
	obs := o.Observed
	if !obs.Observable || obs.ToolCalls["Read"] != 2 || obs.ToolCalls["Grep"] != 1 || *obs.SourceReads != 2 || *obs.SourceBytes != int64(len("package a\n")+len("package b")) {
		t.Fatalf("observed %+v reads %v bytes %v", obs, *obs.SourceReads, *obs.SourceBytes)
	}
}

// Missing is not zero: a transcript without a result, or a result without every counter, gives
// unavailable usage, never zeros.
func TestClaudeParseWithoutAResultHasNoUsage(t *testing.T) {
	b := benchtest.Pilot().Backends[0]
	lines := strings.Split(syntheticTranscript, "\n")
	o := runner.Claude{}.Parse([]byte(strings.Join(lines[:5], "\n")), b)
	if o.Err == "" || o.Usage.Source != record.Unavailable || o.Cost.Source != record.Unavailable || o.Usage.Input != nil {
		t.Fatalf("outcome %+v", o)
	}
	partial := `{"type":"result","subtype":"success","is_error":false,"result":"x","usage":{"input_tokens":3,"output_tokens":1}}`
	o = runner.Claude{}.Parse([]byte(partial), b)
	if o.Usage.Source != record.Unavailable || o.Err != "" {
		t.Fatalf("partial counters: %+v", o)
	}
	failed := `{"type":"result","subtype":"error_max_turns","is_error":true,"result":"","usage":{"input_tokens":3,"cache_creation_input_tokens":0,"cache_read_input_tokens":0,"output_tokens":1}}`
	o = runner.Claude{}.Parse([]byte(failed), b)
	if !strings.Contains(o.Err, "error_max_turns") || o.Usage.Source != record.Reported {
		t.Fatalf("a failed result keeps its usage and says why: %+v", o)
	}
}

// A transcript that ends at the plan's usage limit, or at a rate-limit or overload error the CLI
// gave up retrying, says so in Limit. A failure of another kind does not, and neither does a
// successful answer that happens to mention a rate limit or a 429.
func TestClaudeParseNamesThePlansLimit(t *testing.T) {
	b := benchtest.Pilot().Backends[0]
	initLine := `{"type":"system","subtype":"init","apiKeySource":"none"}` + "\n"
	cases := []struct {
		name, transcript string
		limit            bool
	}{
		{"usage limit result", `{"type":"result","subtype":"success","is_error":true,"result":"Claude AI usage limit reached|1760400000"}`, true},
		{"session limit result", `{"type":"result","subtype":"success","is_error":true,"result":"You've hit your session limit · resets 3:45pm"}`, true},
		{"weekly limit result", `{"type":"result","subtype":"error_during_execution","is_error":true,"result":"You've hit your weekly limit"}`, true},
		{"429 result", `{"type":"result","subtype":"success","is_error":true,"result":"API Error: 429 {\"type\":\"error\",\"error\":{\"type\":\"rate_limit_error\"}}"}`, true},
		{"overloaded result", `{"type":"result","subtype":"success","is_error":true,"result":"API Error: Repeated 529 Overloaded errors"}`, true},
		{"retries exhausted on overload", `{"type":"system","subtype":"api_retry","error":"overloaded","attempt":10,"max_retries":10,"error_status":529}` + "\n" +
			`{"type":"result","subtype":"error_during_execution","is_error":true,"result":""}`, true},
		{"retried overload, then a different error result", `{"type":"system","subtype":"api_retry","error":"overloaded","attempt":10,"max_retries":10,"error_status":529}` + "\n" +
			`{"type":"result","subtype":"success","is_error":true,"result":"API Error: 400 prompt is too long"}`, false},
		{"retries then no result", `{"type":"system","subtype":"api_retry","error":"rate_limit","attempt":3,"max_retries":10,"error_status":429}`, true},
		{"assistant error field", `{"type":"assistant","error":"rate_limit","message":{"content":[{"type":"text","text":"Rate limited"}]}}`, true},
		{"retried then succeeded", `{"type":"system","subtype":"api_retry","error":"rate_limit","attempt":1,"max_retries":10,"error_status":429}` + "\n" +
			`{"type":"result","subtype":"success","is_error":false,"result":"done"}`, false},
		{"retried, got through, then ran out of turns", `{"type":"system","subtype":"api_retry","error":"rate_limit","attempt":1,"max_retries":10,"error_status":429}` + "\n" +
			`{"type":"assistant","message":{"content":[{"type":"text","text":"Looking."}]}}` + "\n" +
			`{"type":"result","subtype":"error_max_turns","is_error":true,"result":""}`, false},
		{"retried, got through, then timed out", `{"type":"system","subtype":"api_retry","error":"overloaded","attempt":1,"max_retries":10,"error_status":529}` + "\n" +
			`{"type":"assistant","message":{"content":[{"type":"text","text":"Looking."}]}}`, false},
		{"usage limit as the whole answer", `{"type":"result","subtype":"success","is_error":false,"result":"Claude AI usage limit reached|1760400000"}`, true},
		{"session limit as the whole answer", `{"type":"result","subtype":"success","is_error":false,"result":"You’ve hit your session limit · resets 3:45pm"}`, true},
		{"answer quotes the limit message", `{"type":"result","subtype":"success","is_error":false,"result":"The CLI prints Claude AI usage limit reached|<epoch> when the plan runs out."}`, false},
		{"answer mentions a rate limit", `{"type":"result","subtype":"success","is_error":false,"result":"The client retries on HTTP 429 and on a rate limit; it handles overloaded servers."}`, false},
		{"status 429", `{"type":"result","subtype":"error_during_execution","is_error":true,"result":"request failed with status 429"}`, true},
		{"a process id 529", `{"type":"result","subtype":"error_during_execution","is_error":true,"result":"(node:529) Warning: a deprecated option"}`, false},
		{"a count of 429", `{"type":"result","subtype":"error_during_execution","is_error":true,"result":"429 tests failed"}`, false},
		{"max turns", `{"type":"result","subtype":"error_max_turns","is_error":true,"result":""}`, false},
		{"another error", `{"type":"result","subtype":"error_during_execution","is_error":true,"result":"Tool permission denied in 4290 ms"}`, false},
		{"no result at all", `{"type":"assistant","message":{"content":[{"type":"text","text":"working on the rate limit code"}]}}`, false},
	}
	for _, c := range cases {
		o := runner.Claude{}.Parse([]byte(initLine+c.transcript+"\n"), b)
		if (o.Limit != "") != c.limit {
			t.Errorf("%s: limit %q", c.name, o.Limit)
		}
		if c.limit && o.Err == "" {
			t.Errorf("%s: a limit is not a completed attempt: %+v", c.name, o)
		}
	}
}

// A refused login is read from the error field of the CLI's last turn, never from text.
func TestClaudeParseNamesARefusedLogin(t *testing.T) {
	b := benchtest.Pilot().Backends[0]
	refused := `{"type":"assistant","error":"authentication_failed","message":{"content":[{"type":"text","text":"Failed to authenticate: this login reached its time limit."}]}}` + "\n"
	turn := `{"type":"assistant","message":{"content":[{"type":"text","text":"Failed to authenticate"}]}}` + "\n"
	sub := `{"type":"assistant","parent_tool_use_id":"t1","message":{"content":[{"type":"text","text":"Looking."}]}}` + "\n"
	subRefused := `{"type":"assistant","parent_tool_use_id":"t1","error":"authentication_failed","message":{}}` + "\n"
	cases := []struct {
		name, transcript, login string
	}{
		{"refused", refused + `{"type":"result","subtype":"success","is_error":true,"result":"Failed to authenticate: this login reached its time limit."}`,
			"Failed to authenticate: this login reached its time limit."},
		{"refused after a turn", turn + refused + `{"type":"result","subtype":"success","is_error":true,"result":"Failed to authenticate"}`, "Failed to authenticate"},
		{"refused, no result", refused, "the CLI reported an authentication_failed error"},
		{"refused, an empty result", refused + `{"type":"result","subtype":"success","is_error":true,"result":""}`, "the CLI reported an authentication_failed error"},
		{"got through afterwards", refused + turn + `{"type":"result","subtype":"error_max_turns","is_error":true,"result":""}`, ""},
		{"an answer about it", turn + `{"type":"result","subtype":"success","is_error":false,"result":"Failed to authenticate is printed on authentication_failed."}`, ""},
		{"another error naming it", `{"type":"result","subtype":"error_during_execution","is_error":true,"result":"the task's server said: Failed to authenticate"}`, ""},
		{"refused, then a sub-agent's late message", refused + sub + `{"type":"result","subtype":"success","is_error":true,"result":"Failed to authenticate"}`, "Failed to authenticate"},
		{"a sub-agent's refusal", subRefused + `{"type":"result","subtype":"error_max_turns","is_error":true,"result":""}`, ""},
		{"refused, yet it answered", refused + `{"type":"result","subtype":"success","is_error":false,"result":"done"}`, ""},
		{"another error field", `{"type":"assistant","error":"invalid_request","message":{}}` + "\n" + `{"type":"result","subtype":"success","is_error":true,"result":"bad"}`, ""},
	}
	for _, c := range cases {
		o := runner.Claude{}.Parse([]byte(c.transcript+"\n"), b)
		if o.Login != c.login || o.Limit != "" {
			t.Errorf("%s: login %q, limit %q", c.name, o.Login, o.Limit)
		}
		if c.login != "" && o.Err == "" {
			t.Errorf("%s: a refused login is not a completed attempt", c.name)
		}
	}
}

// The claude invocation watches its stream for the init event: only the subscription login
// (apiKeySource "none") goes on. Another source, a missing one, or a turn before the init stops it.
func TestClaudeWatchGoesOnOnlyOnTheSubscriptionLogin(t *testing.T) {
	m := benchtest.Pilot()
	cases := []struct {
		name  string
		lines []string
		ok    bool
	}{
		{"subscription", []string{`{"type":"system","subtype":"init","apiKeySource":"none"}`, `{"type":"assistant","message":{}}`}, true},
		{"hooks first", []string{`{"type":"system","subtype":"hook_started"}`, `{"type":"system","subtype":"init","apiKeySource":"none"}`}, true},
		{"an api key", []string{`{"type":"system","subtype":"init","apiKeySource":"ANTHROPIC_API_KEY"}`}, false},
		{"a key helper", []string{`{"type":"system","subtype":"init","apiKeySource":"apiKeyHelper"}`}, false},
		{"no source", []string{`{"type":"system","subtype":"init","session_id":"s"}`}, false},
		{"a null source", []string{`{"type":"system","subtype":"init","apiKeySource":null}`}, false},
		{"a turn before init", []string{`{"type":"assistant","message":{}}`}, false},
	}
	for _, c := range cases {
		inv, err := runner.Claude{}.Command(cell(m, "none"))
		if err != nil || inv.Watch == nil {
			t.Fatalf("%s: no watch (%v)", c.name, err)
		}
		var got error
		for _, l := range c.lines {
			if got = inv.Watch([]byte(l)); got != nil {
				break
			}
		}
		if (got == nil) != c.ok {
			t.Fatalf("%s: watch says %v", c.name, got)
		}
	}
}

// watchLines feeds lines to a fresh claude watch and returns the first error, with its line's index.
func watchLines(t *testing.T, lines []string) (int, error) {
	t.Helper()
	inv, err := runner.Claude{}.Command(cell(benchtest.Pilot(), "none"))
	if err != nil || inv.Watch == nil {
		t.Fatalf("no watch (%v)", err)
	}
	for i, l := range lines {
		if err := inv.Watch([]byte(l)); err != nil {
			return i, err
		}
	}
	return len(lines), nil
}

// fixtureLines is a saved real stream, one event per line.
func fixtureLines(t *testing.T, name string) []string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return strings.Split(strings.TrimRight(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n"), "\n")
}

// Claude Code 2.1.284 writes its hooks' events and a rate_limit_event before its init event (the
// owner's wiring smoke stopped there). The watch accepts that stream up to its end and waits for
// the init; a turn, a result or another event type before the init is still refused, and the init
// still decides.
func TestClaudeWatchAcceptsTheMeterAndHooksBeforeInit(t *testing.T) {
	real := fixtureLines(t, "claude-2.1.284-start.jsonl")
	if i, err := watchLines(t, real); err != nil {
		t.Fatalf("the real stream is refused at line %d: %v", i+1, err)
	}
	cases := []struct {
		name string
		then []string
		ok   bool
	}{
		{"then the subscription init and a turn", []string{`{"type":"system","subtype":"init","apiKeySource":"none"}`, `{"type":"assistant","message":{}}`}, true},
		{"then an api key init", []string{`{"type":"system","subtype":"init","apiKeySource":"ANTHROPIC_API_KEY"}`}, false},
		{"then an init without a source", []string{`{"type":"system","subtype":"init"}`}, false},
		{"then a turn", []string{`{"type":"assistant","message":{}}`}, false},
		{"then a user event", []string{`{"type":"user","message":{}}`}, false},
		{"then a result", []string{`{"type":"result","subtype":"success","is_error":false,"result":"x"}`}, false},
		{"then an unknown event", []string{`{"type":"stream_event"}`}, false},
		{"then another system event and the init", []string{`{"type":"system","subtype":"status"}`, `{"type":"system","subtype":"init","apiKeySource":"none"}`}, true},
	}
	for _, c := range cases {
		_, err := watchLines(t, append(slices.Clone(real), c.then...))
		if (err == nil) != c.ok {
			t.Errorf("%s: watch says %v", c.name, err)
		}
		if err != nil && !strings.Contains(err.Error(), "apiKeySource") {
			t.Errorf("%s: the refusal does not name the login: %v", c.name, err)
		}
	}
}

// Overage is billed beyond the plan: a rate_limit_event with any flag that says overage is in use
// stops the session, before the init or after it. Overage that is only allowed, or off, does not.
func TestClaudeWatchRefusesOverage(t *testing.T) {
	real := fixtureLines(t, "claude-2.1.284-start.jsonl")
	meter := real[len(real)-1]
	if !strings.Contains(meter, `"isUsingOverage":false`) {
		t.Fatalf("the fixture's meter line changed: %s", meter)
	}
	init := `{"type":"system","subtype":"init","apiKeySource":"none"}`
	event := func(info string) string { return `{"type":"rate_limit_event","rate_limit_info":` + info + `}` }
	cases := []struct {
		name  string
		lines []string
		ok    bool
	}{
		{"the real stream, overage in use", append(slices.Clone(real[:len(real)-1]), strings.Replace(meter, `"isUsingOverage":false`, `"isUsingOverage":true`, 1)), false},
		{"in use after the init", []string{init, `{"type":"assistant","message":{}}`, event(`{"status":"allowed","isUsingOverage":true}`)}, false},
		{"an overage status in use", []string{init, event(`{"status":"allowed","overageStatus":"in_use"}`)}, false},
		{"a nested overage flag", []string{init, event(`{"status":"allowed","overage":{"inUse":true}}`)}, false},
		{"a window's overage flag", []string{init, event(`{"unifiedWindows":{"five_hour":{"utilization":0.2,"isUsingOverage":true}}}`)}, false},
		{"overage allowed, not used", []string{init, event(`{"status":"allowed","isUsingOverage":false,"overageStatus":"allowed"}`)}, true},
		{"overage disabled", []string{init, event(`{"status":"allowed","overageDisabled":true,"overageStatus":"rejected"}`)}, true},
		{"a turn quoting the meter", []string{init, `{"type":"user","message":{"content":[{"type":"tool_result","content":"{\"type\":\"rate_limit_event\",\"isUsingOverage\":true}"}]}}`}, true},
	}
	for _, c := range cases {
		_, err := watchLines(t, c.lines)
		if (err == nil) != c.ok {
			t.Errorf("%s: watch says %v", c.name, err)
		}
		if err != nil && (!errors.Is(err, runner.ErrOverage) || errors.Is(err, runner.ErrPlanLimit)) {
			t.Errorf("%s: not an overage refusal: %v", c.name, err)
		}
	}
}

// A rejected meter is the plan's limit, not a refusal for billing; overage in use wins over it.
func TestClaudeWatchTakesARejectedMeterForThePlansLimit(t *testing.T) {
	init := `{"type":"system","subtype":"init","apiKeySource":"none"}`
	rejected := `{"type":"rate_limit_event","rate_limit_info":{"status":"rejected","rateLimitType":"seven_day","resetsAt":1792317600}}`
	for _, lines := range [][]string{{rejected}, {init, rejected}} {
		if _, err := watchLines(t, lines); !errors.Is(err, runner.ErrPlanLimit) || errors.Is(err, runner.ErrOverage) || !strings.Contains(err.Error(), "seven_day") {
			t.Errorf("%q: watch says %v", lines, err)
		}
	}
	both := `{"type":"rate_limit_event","rate_limit_info":{"status":"rejected","isUsingOverage":true}}`
	if _, err := watchLines(t, []string{init, both}); !errors.Is(err, runner.ErrOverage) || errors.Is(err, runner.ErrPlanLimit) {
		t.Errorf("overage and rejected: watch says %v", err)
	}
	for _, status := range []string{"allowed", "allowed_warning"} {
		if _, err := watchLines(t, []string{init, `{"type":"rate_limit_event","rate_limit_info":{"status":"` + status + `"}}`}); err != nil {
			t.Errorf("%s: watch says %v", status, err)
		}
	}
}

// The parser keeps the last reading of each plan window the meter gave: the unified windows, and
// the event's own window when it names one.
func TestClaudeParseReadsThePlansMeter(t *testing.T) {
	b := benchtest.Pilot().Backends[0]
	real := fixtureLines(t, "claude-2.1.284-start.jsonl")
	o := runner.Claude{}.Parse([]byte(strings.Join(real, "\n")), b)
	want := map[string]record.PlanWindow{"five_hour": {Utilization: 0.16, ResetsAt: 1791899400}, "seven_day": {Utilization: 0.72, ResetsAt: 1792317600}}
	if !maps.Equal(o.Meter, want) {
		t.Fatalf("meter %+v", o.Meter)
	}
	later := `{"type":"rate_limit_event","rate_limit_info":{"status":"allowed","rateLimitType":"five_hour","utilization":0.3,"resetsAt":1791899400}}`
	weekly := `{"type":"rate_limit_event","rate_limit_info":{"status":"allowed","rateLimitType":"opus_weekly","utilization":0.5}}`
	o = runner.Claude{}.Parse([]byte(strings.Join(append(real, later, weekly, "not json"), "\n")), b)
	want["five_hour"] = record.PlanWindow{Utilization: 0.3, ResetsAt: 1791899400}
	want["opus_weekly"] = record.PlanWindow{Utilization: 0.5}
	if !maps.Equal(o.Meter, want) {
		t.Fatalf("meter %+v", o.Meter)
	}
	if o := (runner.Claude{}).Parse([]byte(syntheticTranscript), b); o.Meter != nil {
		t.Fatalf("a transcript without a meter: %+v", o.Meter)
	}
}

func TestClaudeWatchFailsClosed(t *testing.T) {
	init := `{"type":"system","subtype":"init","apiKeySource":"none"}`
	for _, bad := range []string{"not json", `{"type":"system",`, `{"type":"rate_limit_event","rate_limit_info":true}`, `{"type":"rate_limit_event","rate_limit_info":[]}`, `{"type":"rate_limit_event","rate_limit_info":null}`, `{"type":"rate_limit_event"}`} {
		t.Run(bad, func(t *testing.T) {
			if _, err := watchLines(t, []string{bad, init}); err == nil {
				t.Fatal("unknown input accepted before init")
			}
			if strings.Contains(bad, "rate_limit_event") {
				if _, err := watchLines(t, []string{init, bad}); err == nil {
					t.Fatal("unknown meter accepted after init")
				}
			}
		})
	}
}

func TestClaudeWatchOverageValues(t *testing.T) {
	for _, value := range []string{`true`, `"true"`, `1`, `-1`, `0.5`, `null`, `"unknown"`, `[]`, `{}`, `{"value":false}`} {
		t.Run(value, func(t *testing.T) {
			for _, prefix := range [][]string{nil, {`{"type":"system","subtype":"init","apiKeySource":"none"}`}} {
				lines := append(slices.Clone(prefix), `{"type":"rate_limit_event","rate_limit_info":{"isUsingOverage":`+value+`}}`)
				if _, err := watchLines(t, lines); !errors.Is(err, runner.ErrOverage) {
					t.Fatalf("unknown or truthy overage accepted: %v", err)
				}
			}
		})
	}
	for _, info := range []string{`{"isUsingOverage":false}`, `{"isUsingOverage":"false"}`, `{"isUsingOverage":0}`, `{"overageStatus":"allowed"}`, `{"overageStatus":"rejected"}`} {
		if _, err := watchLines(t, []string{`{"type":"rate_limit_event","rate_limit_info":` + info + `}`}); err != nil {
			t.Errorf("inactive %s: %v", info, err)
		}
	}
}

func TestClaudeWatchOverageMetadata(t *testing.T) {
	init := `{"type":"system","subtype":"init","apiKeySource":"none"}`
	for _, info := range []string{
		`{"overageStatus":"allowed_warning","overageResetsAt":1792317600,"isUsingOverage":false}`,
		`{"overageResetsAt":null}`,
		`{"overageStatus":"allowed_warning"}`,
		`{"overageStatus":"rejected"}`,
		`{"overageStatus":" Allowed "}`,
		`{"overage":{"resetsAt":null,"inUse":false}}`,
	} {
		for _, prefix := range [][]string{nil, {init}} {
			if _, err := watchLines(t, append(slices.Clone(prefix), `{"type":"rate_limit_event","rate_limit_info":`+info+`}`)); err != nil {
				t.Errorf("metadata %s: %v", info, err)
			}
		}
	}
	for _, info := range []string{
		`{"overageStatus":"allowed_warning","isUsingOverage":true}`,
		`{"USINGOVERAGE":"true"}`,
		`{"overage":{"INUSE":1}}`,
		`{"overage":{"inUse":null}}`,
		`{"overageStatus":"in_use"}`,
		`{"overageStatus":"in_use_billed"}`,
		`{"overageStatus":null}`,
		`{"overageStatus":1}`,
		`{"overageStatus":true}`,
	} {
		if _, err := watchLines(t, []string{`{"type":"rate_limit_event","rate_limit_info":` + info + `}`}); !errors.Is(err, runner.ErrOverage) {
			t.Errorf("use flag %s: %v", info, err)
		}
	}
}

func TestClaudeWatchSkipsWhitespace(t *testing.T) {
	init := `{"type":"system","subtype":"init","apiKeySource":"none"}`
	for _, blank := range []string{"", " ", "\t\r "} {
		if _, err := watchLines(t, []string{blank, init, blank}); err != nil {
			t.Errorf("whitespace %q: %v", blank, err)
		}
		if _, err := watchLines(t, []string{blank, "not json", init}); err == nil {
			t.Errorf("whitespace %q hid an undecodable line", blank)
		}
	}
}
