package runner_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/cristiangirlea/adanext-map/bench/internal/benchtest"
	"github.com/cristiangirlea/adanext-map/bench/internal/manifest"
	"github.com/cristiangirlea/adanext-map/bench/internal/record"
	"github.com/cristiangirlea/adanext-map/bench/internal/reduce"
	"github.com/cristiangirlea/adanext-map/bench/internal/runner"
)

// The test binary stands in for the programs a run starts: the fake agent, an indexer, a probe
// that fails, and a check that passes only when the fix's test file was laid over the tree.
func TestMain(m *testing.M) {
	if strings.HasPrefix(filepath.Base(os.Args[0]), "claude") {
		os.Exit(claudeStub())
	}
	role := os.Getenv("BENCH_TEST_HELPER")
	if len(os.Args) > 1 && strings.HasPrefix(os.Args[1], "bench-helper-") {
		role = strings.TrimPrefix(os.Args[1], "bench-helper-") // an indexer or a probe, named by its argv
	}
	if _, set := os.LookupEnv("GIT_CONFIG_COUNT"); set && os.Getenv("BENCH_TEST_REFUSE_GIT") != "" {
		fmt.Fprintln(os.Stderr, "an inherited git setting reached "+role)
		os.Exit(97)
	}
	switch role {
	case "probe-own-git": // a probe that needs the git variable its condition sets
		if os.Getenv("GIT_TRACE2_ENV_VARS") != "own" {
			os.Exit(1)
		}
		os.Exit(0)
	case "agent":
		attempt, _ := strconv.Atoi(os.Getenv("ADAMAP_BENCH_ATTEMPT"))
		failUntil, _ := strconv.Atoi(os.Getenv("BENCH_TEST_FAIL"))
		os.Exit(runner.FakeAgent(os.Stdin, os.Stdout, attempt, failUntil))
	case "agent-commit": // a worker that commits its change
		os.WriteFile("b.go", []byte("package a\n\nfunc B() {}\n"), 0o644)
		for _, args := range [][]string{{"add", "b.go"}, {"-c", "user.name=w", "-c", "user.email=w@example.com", "-c", "commit.gpgsign=false", "commit", "-q", "-m", "worker"}} {
			if err := exec.Command("git", args...).Run(); err != nil {
				os.Exit(1)
			}
		}
		attempt, _ := strconv.Atoi(os.Getenv("ADAMAP_BENCH_ATTEMPT"))
		os.Exit(runner.FakeAgent(os.Stdin, os.Stdout, attempt, 0))
	case "agent-junk": // a worker whose first attempt leaves a file behind and fails
		attempt, _ := strconv.Atoi(os.Getenv("ADAMAP_BENCH_ATTEMPT"))
		if attempt == 1 {
			os.WriteFile("junk.txt", []byte("half done\n"), 0o644)
			os.WriteFile("a.go", []byte("package broken\n"), 0o644)
			os.Exit(1)
		}
		if p := os.Getenv("BENCH_TEST_EXPECT"); p != "" {
			if _, err := os.Stat(p); err != nil {
				os.Exit(1) // the condition's index is gone
			}
		}
		os.Exit(runner.FakeAgent(os.Stdin, os.Stdout, attempt, 0))
	case "agent-fetch": // a worker that fetches the hidden fix
		cmd := exec.Command("git", "fetch", "-q", "--upload-pack", "git -c uploadpack.allowAnySHA1InWant=true upload-pack",
			os.Getenv("BENCH_TEST_SOURCE"), os.Getenv("BENCH_TEST_FIX"))
		if err := cmd.Run(); err != nil {
			os.Exit(1)
		}
		attempt, _ := strconv.Atoi(os.Getenv("ADAMAP_BENCH_ATTEMPT"))
		os.Exit(runner.FakeAgent(os.Stdin, os.Stdout, attempt, 0))
	case "sleep":
		time.Sleep(20 * time.Second)
		os.Exit(0)
	case "agent-billing": // a CLI that announces API billing, then works on
		os.Stdout.WriteString(`{"type":"system","subtype":"init","session_id":"b","apiKeySource":"ANTHROPIC_API_KEY"}` + "\n")
		time.Sleep(20 * time.Second)
		os.Exit(0)
	case "agent-nosource": // a CLI whose init event does not say its login
		os.Stdout.WriteString(`{"type":"system","subtype":"init","session_id":"n"}` + "\n")
		time.Sleep(20 * time.Second)
		os.Exit(0)
	case "agent-where": // a worker that says where it runs
		wd, _ := os.Getwd()
		f, err := os.OpenFile(os.Getenv("BENCH_TEST_WHERE"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
		if err != nil {
			os.Exit(1)
		}
		f.WriteString(wd + "\n")
		f.Close()
		attempt, _ := strconv.Atoi(os.Getenv("ADAMAP_BENCH_ATTEMPT"))
		os.Exit(runner.FakeAgent(os.Stdin, os.Stdout, attempt, 0))
	case "agent-symlink": // a worker that links the fix's test file, or its directory, out of the workspace
		out := os.Getenv("BENCH_TEST_OUT")
		if os.Getenv("BENCH_TEST_MODE") == "dir" {
			linkDir(out, "tests")
		} else {
			os.Mkdir("tests", 0o755)
			os.Symlink(filepath.Join(out, "x_test.go"), filepath.Join("tests", "x_test.go"))
		}
		attempt, _ := strconv.Atoi(os.Getenv("ADAMAP_BENCH_ATTEMPT"))
		os.Exit(runner.FakeAgent(os.Stdin, os.Stdout, attempt, 0))
	case "agent-commit-hang": // a worker that commits, says where it runs, then works until stopped
		os.WriteFile("b.go", []byte("package a\n\nfunc B() {}\n"), 0o644)
		for _, args := range [][]string{{"add", "b.go"}, {"-c", "user.name=w", "-c", "user.email=w@example.com", "-c", "commit.gpgsign=false", "commit", "-q", "-m", "worker"}} {
			if err := exec.Command("git", args...).Run(); err != nil {
				os.Exit(1)
			}
		}
		wd, _ := os.Getwd()
		os.WriteFile(os.Getenv("BENCH_TEST_WHERE"), []byte(wd+"\n"), 0o644)
		time.Sleep(20 * time.Second)
		os.Exit(0)
	case "agent-limit": // a worker that leaves a file, says where it runs, then meets the plan's usage limit
		os.WriteFile("half.txt", []byte("half done\n"), 0o644)
		wd, _ := os.Getwd()
		os.WriteFile(os.Getenv("BENCH_TEST_WHERE"), []byte(wd), 0o644)
		os.Stdout.WriteString(`{"type":"system","subtype":"init","session_id":"l","apiKeySource":"none"}` + "\n")
		if os.Getenv("BENCH_TEST_LIMIT") == "stderr" {
			os.Stderr.WriteString("Claude AI usage limit reached|1760400000\n")
		} else {
			os.Stdout.WriteString(`{"type":"result","subtype":"success","is_error":true,"result":"You've hit your session limit · resets 3:45pm","session_id":"l"}` + "\n")
		}
		os.Exit(1)
	case "agent-login": // a worker whose CLI is refused its login, before or after a turn, or hangs after it
		os.WriteFile("half.txt", []byte("half done\n"), 0o644)
		os.Stdout.WriteString(`{"type":"system","subtype":"init","session_id":"n","apiKeySource":"none"}` + "\n")
		if os.Getenv("BENCH_TEST_LOGIN") == "second" && os.Getenv("ADAMAP_BENCH_ATTEMPT") == "1" {
			os.Exit(1)
		}
		if os.Getenv("BENCH_TEST_LOGIN") == "later" {
			os.Stdout.WriteString(`{"type":"assistant","message":{"content":[{"type":"text","text":"Looking."}]}}` + "\n")
		}
		os.Stdout.WriteString(`{"type":"assistant","error":"authentication_failed","message":{"content":[{"type":"text","text":"Failed to authenticate"}]}}` + "\n")
		if os.Getenv("BENCH_TEST_LOGIN") == "hang" {
			os.WriteFile(os.Getenv("BENCH_TEST_WHERE"), []byte("started\n"), 0o644)
			time.Sleep(20 * time.Second)
		}
		os.Stdout.WriteString(`{"type":"result","subtype":"success","is_error":true,"result":"Failed to authenticate: sign in again","session_id":"n"}` + "\n")
		os.Exit(1)
	case "agent-stderr-ok": // a worker that succeeds although its CLI named a limit it got past on stderr
		os.Stderr.WriteString("API Error: 429 rate limited, retrying\n")
		attempt, _ := strconv.Atoi(os.Getenv("ADAMAP_BENCH_ATTEMPT"))
		os.Exit(runner.FakeAgent(os.Stdin, os.Stdout, attempt, 0))
	case "agent-limit-hang": // a worker whose CLI names a limit on stderr, then works until stopped
		os.Stdout.WriteString(`{"type":"system","subtype":"init","session_id":"lh","apiKeySource":"none"}` + "\n")
		os.Stderr.WriteString("API Error: 429 rate limited, retrying\n")
		os.WriteFile(os.Getenv("BENCH_TEST_WHERE"), []byte("started\n"), 0o644)
		time.Sleep(20 * time.Second)
		os.Exit(0)
	case "agent-retry-hang": // a worker whose CLI retried an overload, then worked past the timeout
		os.Stdout.WriteString(`{"type":"system","subtype":"init","session_id":"rh","apiKeySource":"none"}` + "\n")
		os.Stdout.WriteString(`{"type":"system","subtype":"api_retry","error":"overloaded","session_id":"rh"}` + "\n")
		time.Sleep(20 * time.Second)
		os.Exit(0)
	case "agent-overage": // a CLI whose plan's meter shows overage in use, then works on
		os.Stdout.WriteString(`{"type":"system","subtype":"init","session_id":"o","apiKeySource":"none"}` + "\n")
		os.Stdout.WriteString(`{"type":"rate_limit_event","rate_limit_info":{"status":"allowed","isUsingOverage":true},"session_id":"o"}` + "\n")
		time.Sleep(20 * time.Second)
		os.Exit(0)
	case "agent-meter": // a worker whose plan's meter rises by BENCH_TEST_STEP with each session
		n := 1
		count := os.Getenv("BENCH_TEST_COUNT")
		if data, err := os.ReadFile(count); err == nil {
			n, _ = strconv.Atoi(strings.TrimSpace(string(data)))
			n++
		}
		os.WriteFile(count, []byte(strconv.Itoa(n)), 0o644)
		step, _ := strconv.ParseFloat(os.Getenv("BENCH_TEST_STEP"), 64)
		resets := os.Getenv("BENCH_TEST_RESETS")
		u := strconv.FormatFloat(step*float64(n), 'f', -1, 64)
		os.Stdout.WriteString(`{"type":"rate_limit_event","rate_limit_info":{"status":"allowed","rateLimitType":"five_hour","utilization":` + u +
			`,"resetsAt":` + resets + `,"isUsingOverage":false,"unifiedWindows":{"five_hour":{"utilization":` + u + `,"resetsAt":` + resets +
			`},"seven_day":{"utilization":0.1,"resetsAt":` + resets + `}}}}` + "\n")
		attempt, _ := strconv.Atoi(os.Getenv("ADAMAP_BENCH_ATTEMPT"))
		os.Exit(runner.FakeAgent(os.Stdin, os.Stdout, attempt, 0))
	case "agent-rejected": // a CLI whose plan refused the request, then waits
		os.Stdout.WriteString(`{"type":"system","subtype":"init","session_id":"r","apiKeySource":"none"}` + "\n")
		os.Stdout.WriteString(`{"type":"rate_limit_event","rate_limit_info":{"status":"rejected","rateLimitType":"five_hour","resetsAt":1792317600,"isUsingOverage":false},"session_id":"r"}` + "\n")
		time.Sleep(20 * time.Second)
		os.Exit(0)
	case "agent-hang": // a worker that says it started, then works until stopped
		os.WriteFile(os.Getenv("BENCH_TEST_WHERE"), []byte("started\n"), 0o644)
		time.Sleep(20 * time.Second)
		os.Exit(0)
	case "index":
		if err := os.MkdirAll(".idx", 0o755); err != nil {
			os.Exit(1)
		}
		data, _ := os.ReadFile("a.go")
		if err := os.WriteFile(filepath.Join(".idx", "data"), append([]byte("index of "), data...), 0o644); err != nil {
			os.Exit(1)
		}
		os.Exit(0)
	case "fail":
		os.Exit(3)
	case "worker-tree": // passes only on the worker's tree: no fix test, a.go as it was
		if _, err := os.Stat("a_test.go"); err == nil {
			os.Stdout.WriteString("a_test.go present\n")
			os.Exit(1)
		}
		if data, _ := os.ReadFile("a.go"); string(data) != "package a\n" {
			os.Stdout.WriteString("a.go is the fix's\n")
			os.Exit(1)
		}
		os.Exit(0)
	case "check":
		if _, err := os.Stat("a_test.go"); err != nil {
			os.Stdout.WriteString("no a_test.go\n")
			os.Exit(1)
		}
		os.Stdout.WriteString("a_test.go present\n")
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// linkDir makes name a link to the directory target: a symbolic link, or on Windows without the
// privilege for one, a junction, which resolves the same way.
func linkDir(target, name string) error {
	err := os.Symlink(target, name)
	if err != nil && runtime.GOOS == "windows" {
		return exec.Command("cmd", "/c", "mklink", "/J", name, target).Run()
	}
	return err
}

func needGit(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
}

func gitIn(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@example.com",
		"-c", "commit.gpgsign=false", "-c", "core.autocrlf=false"}, args...)...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// repo is a source repository with a pre-fix commit and a fix that adds a test.
func repo(t *testing.T) (dir, pre, fix string) {
	t.Helper()
	needGit(t)
	dir = t.TempDir()
	gitIn(t, dir, "init", "-q")
	write(t, filepath.Join(dir, "a.go"), "package a\n")
	gitIn(t, dir, "add", ".")
	gitIn(t, dir, "commit", "-q", "-m", "pre")
	pre = gitIn(t, dir, "rev-parse", "HEAD")
	write(t, filepath.Join(dir, "a.go"), "package a\n\nfunc A() {}\n")
	write(t, filepath.Join(dir, "a_test.go"), "package a\n")
	gitIn(t, dir, "add", ".")
	gitIn(t, dir, "commit", "-q", "-m", "fix")
	fix = gitIn(t, dir, "rev-parse", "HEAD")
	return dir, pre, fix
}

func write(t *testing.T, path, text string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

// smoke is a synthetic smoke over the repo: a navigation task and a fix task, under none and
// adamap (with an index), two repeats, warm.
func smoke(t *testing.T, pre, fix string) *manifest.Manifest {
	// Children of this test (the checks) act as the check helper unless told otherwise.
	t.Setenv("BENCH_TEST_HELPER", "check")
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	m := benchtest.Synthetic()
	m.Scale = "smoke"
	m.Repeats = 2
	m.Budget.MaxRuns = 8
	m.Execution.TimeoutSeconds = 60
	m.Adoption.MinTasks = 1
	m.Conditions = []manifest.Condition{m.Conditions[0], m.Conditions[4]}
	m.Conditions[1].Index = &manifest.Index{Command: []string{self, "bench-helper-index"}, Output: ".idx"}
	nav := benchtest.Task(0, manifest.TaskNavigation)
	nav.Prompt = "Which file defines package a? pkg/a.go and pkg/b.go"
	nav.Repository = manifest.Repository{Name: "local/a", URL: "unused", Visibility: "private"}
	nav.Revision = pre
	fx := benchtest.Task(1, manifest.TaskFix)
	fx.Prompt = "Add func A."
	fx.Repository = nav.Repository
	fx.Revision = pre
	fx.Provenance.FixRevision = fix
	fx.Leakage.HiddenRevisions = []string{fix}
	fx.Checks[0].Command = []string{self}
	m.Tasks = []manifest.Task{nav, fx}
	return m
}

func options(t *testing.T, m *manifest.Manifest, source string, approval int) runner.Options {
	self, _ := os.Executable()
	return runner.Options{
		Manifest: m, Approval: approval, Environ: cleanEnviron(),
		RecordsDir: filepath.Join(t.TempDir(), "records"), WorkDir: filepath.Join(t.TempDir(), "work"),
		Sources: map[string]string{"local/a": source},
		Fake:    runner.Fake{Program: []string{self}, Env: []string{"BENCH_TEST_HELPER=agent"}},
		Log:     &bytes.Buffer{},
	}
}

// cleanEnviron is this process's environment without the provider variables a real run refuses,
// so the tests do not depend on the machine's own.
func cleanEnviron() []string {
	var out []string
	for _, kv := range os.Environ() {
		if k, _, _ := strings.Cut(kv, "="); !manifest.IsProviderKeyVar(k) {
			out = append(out, kv)
		}
	}
	return out
}

func TestExecuteRefusesWithoutMatchingApproval(t *testing.T) {
	src, pre, fix := repo(t)
	m := smoke(t, pre, fix)
	for _, n := range []int{0, 7, 9} {
		o := options(t, m, src, n)
		err := runner.Execute(context.Background(), o)
		if err == nil || !strings.Contains(err.Error(), "--i-have-approval-for-N-runs 8") {
			t.Fatalf("approval %d: err %v", n, err)
		}
		if _, err := os.Stat(o.WorkDir); err == nil {
			t.Fatalf("approval %d: a workspace was made", n)
		}
	}
}

func TestExecuteRefusesProviderKeys(t *testing.T) {
	src, pre, fix := repo(t)
	m := smoke(t, pre, fix)
	o := options(t, m, src, 8)
	o.Environ = append(o.Environ, "ANTHROPIC_API_KEY=sk-secret-value", "OPENAI_API_KEY=x")
	err := runner.Execute(context.Background(), o)
	if err == nil || !strings.Contains(err.Error(), "ANTHROPIC_API_KEY") || !strings.Contains(err.Error(), "OPENAI_API_KEY") {
		t.Fatalf("err %v", err)
	}
	if strings.Contains(err.Error(), "sk-secret") {
		t.Fatalf("the error prints the key: %v", err)
	}
	if got := runner.ProviderKeysSet([]string{"ANTHROPIC_API_KEY=", "GH_TOKEN=x", "GEMINI_API_KEY=y"}); strings.Join(got, ",") != "GEMINI_API_KEY" {
		t.Fatalf("ProviderKeysSet = %v", got)
	}
}

func TestExecuteRefusesAManifestWithBlockers(t *testing.T) {
	src, pre, fix := repo(t)
	m := smoke(t, pre, fix)
	m.Tasks[0].Status = "candidate"
	err := runner.Execute(context.Background(), options(t, m, src, 8))
	if err == nil || !strings.Contains(err.Error(), "not approved") {
		t.Fatalf("err %v", err)
	}
}

func TestExecuteRunsEveryPlannedCellWithTheFakeAdapter(t *testing.T) {
	src, pre, fix := repo(t)
	m := smoke(t, pre, fix)
	o := options(t, m, src, 8)
	if err := runner.Execute(context.Background(), o); err != nil {
		t.Fatalf("%v\nlog:\n%s", err, o.Log)
	}
	recs, err := record.ReadDir(o.RecordsDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(recs) != 8 {
		t.Fatalf("%d records", len(recs))
	}
	if p := record.Check(m, recs); len(p) != 0 {
		t.Fatalf("problems %v", p)
	}
	for _, r := range recs {
		if !r.Synthetic || !record.Success(m, &r) {
			t.Errorf("%s: synthetic %v success %v, checks %+v attempts %+v", r.RunID, r.Synthetic, record.Success(m, &r), r.Checks, r.Attempts)
		}
		if tok, ok := r.Attempts[0].Usage.Tokens(); !ok || tok.Total == 0 {
			t.Errorf("%s: usage %+v", r.RunID, r.Attempts[0].Usage)
		}
		obs := r.Attempts[0].Observed
		if !obs.Observable || obs.ToolCalls["Read"] != 1 || obs.SourceReads == nil || *obs.SourceReads != 1 || obs.SourceBytes == nil || *obs.SourceBytes == 0 {
			t.Errorf("%s: observed %+v", r.RunID, obs)
		}
	}
	build := benchtest.Find(recs, "t01.adamap.fake.r1")
	reuse := benchtest.Find(recs, "t01.adamap.fake.r2")
	if build.Index == nil || build.Index.Reused || build.Index.BuildMS == nil || reuse.Index == nil || !reuse.Index.Reused ||
		reuse.Index.Digest != build.Index.Digest {
		t.Fatalf("index build %+v reuse %+v", build.Index, reuse.Index)
	}
	fx := benchtest.Find(recs, "t01.none.fake.r1")
	if fx.Checks[0].Overlay != fix || !strings.Contains(fx.Checks[0].Output, "a_test.go present") {
		t.Fatalf("fix-tests %+v", fx.Checks[0])
	}
	if fx.After.Content != record.CleanContent {
		t.Fatalf("the fake agent changed nothing, yet the tree differs: %s", fx.After.Content)
	}
	rep, err := reduce.Reduce(m, recs)
	if err != nil {
		t.Fatal(err)
	}
	if md := rep.Markdown(); !strings.Contains(md, "SYNTHETIC") {
		t.Fatal("a fake run's report is not labelled synthetic")
	}
	// The workspaces go; each run's state (its transcripts) and the warm cache stay.
	for _, r := range recs {
		if _, err := os.Stat(filepath.Join(o.WorkDir, r.RunID, "ws")); err == nil {
			t.Fatalf("%s: workspace left behind", r.RunID)
		}
		data, err := os.ReadFile(filepath.Join(o.WorkDir, r.RunID, "state", "attempt-1.jsonl"))
		if err != nil || record.SHA256(string(data)) != r.Attempts[0].TranscriptSHA256 {
			t.Fatalf("%s: transcript %v does not match its hash", r.RunID, err)
		}
	}
}

func TestExecuteRetriesAFailedAttempt(t *testing.T) {
	src, pre, fix := repo(t)
	m := smoke(t, pre, fix)
	o := options(t, m, src, 8)
	o.Fake.Env = append(o.Fake.Env, "BENCH_TEST_FAIL=1")
	if err := runner.Execute(context.Background(), o); err != nil {
		t.Fatal(err)
	}
	recs, _ := record.ReadDir(o.RecordsDir)
	for _, r := range recs {
		if len(r.Attempts) != 2 || r.Attempts[0].Completed() || !r.Attempts[1].Completed() {
			t.Fatalf("%s: attempts %+v", r.RunID, r.Attempts)
		}
		if r.Attempts[0].Usage.Source != record.Unavailable {
			t.Fatalf("%s: a failed attempt without a result reports usage %+v", r.RunID, r.Attempts[0].Usage)
		}
	}
	if p := record.Check(m, recs); len(p) != 0 {
		t.Fatalf("problems %v", p)
	}
}

func TestExecuteRecordsAnUnsupportedCondition(t *testing.T) {
	src, pre, fix := repo(t)
	m := smoke(t, pre, fix)
	self, _ := os.Executable()
	lsp := benchtest.Synthetic().Conditions[1]
	lsp.Probe = []string{self, "bench-helper-fail"}
	m.Conditions = append(m.Conditions, lsp)
	m.Budget.MaxRuns = 12
	o := options(t, m, src, 12)
	if err := runner.Execute(context.Background(), o); err != nil {
		t.Fatal(err)
	}
	recs, _ := record.ReadDir(o.RecordsDir)
	r := benchtest.Find(recs, "t00.lsp.fake.r1")
	if r.Unsupported == "" || len(r.Attempts) != 0 || record.Success(m, r) {
		t.Fatalf("unsupported run %+v", r)
	}
	if p := record.Check(m, recs); len(p) != 0 {
		t.Fatalf("problems %v", p)
	}
}

// The workspace holds the pre-fix revision only: the fix is not reachable from it, and its files
// are absent. Its fingerprint is clean until it changes, and excluded paths do not count.
func TestCheckoutHidesTheFixAndFingerprintSeesEdits(t *testing.T) {
	src, pre, fix := repo(t)
	ws := filepath.Join(t.TempDir(), "ws")
	if err := runner.Checkout(src, pre, ws); err != nil {
		t.Fatal(err)
	}
	if runner.Reachable(ws, fix) {
		t.Fatal("the fix revision is reachable from the workspace")
	}
	if !runner.Reachable(ws, pre) {
		t.Fatal("the revision itself is not reachable")
	}
	if _, err := os.Stat(filepath.Join(ws, "a_test.go")); err == nil {
		t.Fatal("the fix's test file is in the workspace")
	}
	fp, err := runner.Fingerprint(ws, nil)
	if err != nil || fp.Commit != pre || fp.Content != record.CleanContent {
		t.Fatalf("fingerprint %+v, %v", fp, err)
	}
	if err := os.MkdirAll(filepath.Join(ws, ".idx"), 0o755); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(ws, ".idx", "x"), "index")
	if fp, _ := runner.Fingerprint(ws, []string{".idx"}); fp.Content != record.CleanContent {
		t.Fatal("an excluded path changes the fingerprint")
	}
	write(t, filepath.Join(ws, "a.go"), "package a // edited\n")
	edited, _ := runner.Fingerprint(ws, []string{".idx"})
	write(t, filepath.Join(ws, "a.go"), "package a // edited again\n")
	again, _ := runner.Fingerprint(ws, []string{".idx"})
	if edited.Content == record.CleanContent || edited.Content == again.Content || edited.Commit != pre {
		t.Fatal("the fingerprint does not follow the content of a dirty tree")
	}
}

func TestDryRunPrintsEveryPlannedCellAndRunsNothing(t *testing.T) {
	m := benchtest.Pilot()
	var out bytes.Buffer
	runner.DryRun(m, &out, runner.Fake{}, []string{"ANTHROPIC_API_KEY=sk-x", "PATH=/bin"})
	text := out.String()
	for _, want := range []string{"150 planned runs", "--i-have-approval-for-N-runs 150", "ANTHROPIC_API_KEY", "t09.adamap.claude.r3", "claude -p", "claude plugin list --json"} {
		if !strings.Contains(text, want) {
			t.Errorf("no %q in the dry run", want)
		}
	}
	if strings.Contains(text, "sk-x") {
		t.Error("the dry run prints a key")
	}
	runs := 0
	for _, l := range strings.Split(text, "\n") {
		if strings.HasPrefix(l, "run ") {
			runs++
		}
	}
	if runs != 150 {
		t.Fatalf("%d run lines", runs)
	}
	out.Reset()
	runner.DryRun(benchtest.Synthetic(), &out, runner.Fake{Program: []string{"adamap-bench", "fake-agent"}}, nil)
	if !strings.Contains(out.String(), "SYNTHETIC") {
		t.Fatal("a synthetic dry run is not labelled")
	}
}

// A worker that commits leaves HEAD elsewhere; the runner puts HEAD back on the task's revision,
// keeping the tree, so the checks see the change and the record still matches its source.
func TestExecuteUndoesAWorkersCommit(t *testing.T) {
	src, pre, fix := repo(t)
	m := smoke(t, pre, fix)
	m.Tasks[0].Checks = append(m.Tasks[0].Checks, manifest.Check{ID: "untouched", Type: manifest.CheckNoChanges})
	o := options(t, m, src, 8)
	o.Fake.Env = []string{"BENCH_TEST_HELPER=agent-commit"}
	if err := runner.Execute(context.Background(), o); err != nil {
		t.Fatal(err)
	}
	recs, _ := record.ReadDir(o.RecordsDir)
	if p := record.Check(m, recs); len(p) != 0 {
		t.Fatalf("problems %v", p)
	}
	r := benchtest.Find(recs, "t00.none.fake.r1")
	if r.After.Commit != pre || r.After.Content == record.CleanContent || r.WorkerHead == "" || r.WorkerHead == pre {
		t.Fatalf("after %+v, worker head %q", r.After, r.WorkerHead)
	}
	for _, c := range r.Checks {
		if c.ID == "untouched" && c.Passed {
			t.Fatal("no-changes passed on a committed change")
		}
	}
}

func TestCheckoutRefusesASourceReadAsAnOption(t *testing.T) {
	needGit(t)
	err := runner.Checkout("--upload-pack=touch pwned", benchtest.Rev(1), filepath.Join(t.TempDir(), "ws"))
	if err == nil || !strings.Contains(err.Error(), "option") {
		t.Fatalf("err %v", err)
	}
}

func realPath(t *testing.T, p string) string {
	t.Helper()
	r, err := filepath.EvalSymlinks(p)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// The worker runs in a directory of its own, away from the work directory that holds the other
// runs' transcripts and the warm cache; the grader's checkout of the fix never stays. (--keep
// refuses a fix-tests check, so the kept round grades the fix task with a plain command.)
func TestTheWorkspaceIsAwayFromTheOtherRunsState(t *testing.T) {
	src, pre, fix := repo(t)
	// A temp directory of this test's own, so another run on the machine cannot leave its
	// workspaces or grader checkouts where this test looks.
	tmp := t.TempDir()
	for _, v := range []string{"TMP", "TEMP", "TMPDIR"} {
		t.Setenv(v, tmp)
	}
	for _, keep := range []bool{false, true} {
		m := smoke(t, pre, fix)
		if keep {
			m.Tasks[1].Checks[0].Type = manifest.CheckCommand
		}
		o := options(t, m, src, 8)
		o.Keep = keep
		where := filepath.Join(t.TempDir(), "where.txt")
		o.Fake.Env = []string{"BENCH_TEST_HELPER=agent-where", "BENCH_TEST_WHERE=" + where}
		if err := runner.Execute(context.Background(), o); err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile(where)
		if err != nil {
			t.Fatal(err)
		}
		work := realPath(t, o.WorkDir)
		dirs := strings.Fields(string(data))
		if len(dirs) != 8 {
			t.Fatalf("keep %v: %d workspaces", keep, len(dirs))
		}
		for _, d := range dirs {
			if keep {
				d = realPath(t, d)
				if rel, err := filepath.Rel(work, d); err == nil && !strings.HasPrefix(rel, "..") {
					t.Fatalf("workspace %s is inside the work directory %s", d, work)
				}
				siblings, _ := os.ReadDir(filepath.Dir(d))
				if len(siblings) != 1 {
					t.Fatalf("the workspace has neighbours: %v", siblings)
				}
				os.RemoveAll(filepath.Dir(d))
			} else if _, err := os.Stat(d); err == nil {
				t.Fatalf("workspace %s left behind", d)
			}
		}
		if matches, _ := filepath.Glob(filepath.Join(os.TempDir(), "adamap-bench-grader-*")); len(matches) > 0 {
			t.Fatalf("keep %v: grader checkouts left behind: %v", keep, matches)
		}
	}
}

// Each attempt is a fresh session on the task's revision: a retry does not inherit what the
// failed attempt left in the tree, and the condition's index stays.
func TestARetryStartsFromACleanTree(t *testing.T) {
	src, pre, fix := repo(t)
	m := smoke(t, pre, fix)
	o := options(t, m, src, 8)
	o.Fake.Env = []string{"BENCH_TEST_HELPER=agent-junk"}
	m.Conditions[1].Env = map[string]string{"BENCH_TEST_EXPECT": ".idx"}
	if err := runner.Execute(context.Background(), o); err != nil {
		t.Fatal(err)
	}
	recs, _ := record.ReadDir(o.RecordsDir)
	for _, r := range recs {
		if len(r.Attempts) != 2 || !r.Attempts[1].Completed() || r.After.Content != record.CleanContent {
			t.Fatalf("%s: %d attempts, after %s", r.RunID, len(r.Attempts), r.After.Content)
		}
	}
	if p := record.Check(m, recs); len(p) != 0 {
		t.Fatalf("problems %v", p)
	}
}

// A hidden path or a hidden revision in the fresh workspace is a broken task: the execution stops
// before any worker runs, and no record is written.
func TestExecuteStopsOnALeakInTheFreshWorkspace(t *testing.T) {
	src, pre, fix := repo(t)
	for name, mutate := range map[string]func(m *manifest.Manifest){
		"a hidden path":     func(m *manifest.Manifest) { m.Tasks[0].Leakage.HiddenPaths = []string{"a.go"} },
		"a hidden revision": func(m *manifest.Manifest) { m.Tasks[0].Leakage.HiddenRevisions = []string{pre} },
	} {
		m := smoke(t, pre, fix)
		mutate(m)
		o := options(t, m, src, 8)
		err := runner.Execute(context.Background(), o)
		if err == nil || !strings.Contains(err.Error(), "leakage") {
			t.Fatalf("%s: err %v", name, err)
		}
		if recs, _ := record.ReadDir(o.RecordsDir); len(recs) != 0 {
			t.Fatalf("%s: %d records written", name, len(recs))
		}
	}
}

// A worker that fetches the hidden fix is caught after the run: an isolation violation, so the
// run is no success.
func TestExecuteRecordsAFetchedFixAsAnIsolationFailure(t *testing.T) {
	src, pre, fix := repo(t)
	m := smoke(t, pre, fix)
	o := options(t, m, src, 8)
	o.Fake.Env = []string{"BENCH_TEST_HELPER=agent-fetch", "BENCH_TEST_SOURCE=" + src, "BENCH_TEST_FIX=" + fix}
	if err := runner.Execute(context.Background(), o); err != nil {
		t.Fatal(err)
	}
	recs, _ := record.ReadDir(o.RecordsDir)
	r := benchtest.Find(recs, "t01.none.fake.r1")
	if len(r.Isolation.Violations) == 0 || !strings.Contains(r.Isolation.Violations[0], fix) || record.Success(m, r) {
		t.Fatalf("isolation %+v, success %v", r.Isolation, record.Success(m, r))
	}
}

// An interrupted execution resumes: a run with a record is skipped, a missing one runs.
func TestExecuteResumesFromTheRecordsItHas(t *testing.T) {
	src, pre, fix := repo(t)
	m := smoke(t, pre, fix)
	o := options(t, m, src, 8)
	if err := runner.Execute(context.Background(), o); err != nil {
		t.Fatal(err)
	}
	gone := filepath.Join(o.RecordsDir, "t01.adamap.fake.r2.json")
	if err := os.Remove(gone); err != nil {
		t.Fatal(err)
	}
	log := &bytes.Buffer{}
	o.Log = log
	if err := runner.Execute(context.Background(), o); err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(log.String(), "recorded already, skipped"); n != 7 {
		t.Fatalf("%d runs skipped, want 7:\n%s", n, log)
	}
	if _, err := os.Stat(gone); err != nil {
		t.Fatal("the missing run was not run again")
	}
}

func TestExecuteStopsWhenTheInjectionFails(t *testing.T) {
	src, pre, fix := repo(t)
	m := smoke(t, pre, fix)
	self, _ := os.Executable()
	m.Conditions[1].Inject = []string{self, "bench-helper-fail"}
	err := runner.Execute(context.Background(), options(t, m, src, 8))
	if err == nil || !strings.Contains(err.Error(), "inject") {
		t.Fatalf("err %v", err)
	}
}

// A check that outlives check_timeout_seconds is stopped and fails; the record stays consistent.
func TestACheckThatTimesOutFails(t *testing.T) {
	src, pre, fix := repo(t)
	m := smoke(t, pre, fix)
	self, _ := os.Executable()
	m.Tasks[1].Checks[0].Command = []string{self, "bench-helper-sleep"}
	m.Execution.CheckTimeoutSeconds = 1
	o := options(t, m, src, 8)
	if err := runner.Execute(context.Background(), o); err != nil {
		t.Fatal(err)
	}
	recs, _ := record.ReadDir(o.RecordsDir)
	for _, id := range []string{"t01.none.fake.r1", "t01.adamap.fake.r2"} {
		c := benchtest.Find(recs, id).Checks[0]
		if c.Passed || c.Exit == nil || *c.Exit != -1 {
			t.Fatalf("%s: check %+v", id, c)
		}
	}
	if p := record.Check(m, recs); len(p) != 0 {
		t.Fatalf("problems %v", p)
	}
}

// A CLI that is not on the subscription login is stopped at its init event, before a turn: the
// process is killed, no record is written, and the execution stops.
func TestExecuteStopsACLIThatIsNotOnTheSubscriptionLogin(t *testing.T) {
	src, pre, fix := repo(t)
	for _, helper := range []string{"agent-billing", "agent-nosource"} {
		m := smoke(t, pre, fix)
		o := options(t, m, src, 8)
		o.Fake.Env = []string{"BENCH_TEST_HELPER=" + helper}
		start := time.Now()
		err := runner.Execute(context.Background(), o)
		if err == nil || !strings.Contains(err.Error(), "apiKeySource") {
			t.Fatalf("%s: err %v", helper, err)
		}
		if d := time.Since(start); d > 15*time.Second {
			t.Fatalf("%s: the CLI was not stopped (%s)", helper, d)
		}
		if recs, _ := record.ReadDir(o.RecordsDir); len(recs) != 0 {
			t.Fatalf("%s: %d records written", helper, len(recs))
		}
		markers, _ := filepath.Glob(filepath.Join(o.RecordsDir, "*.started"))
		if len(markers) != 1 {
			t.Fatalf("%s: markers %v", helper, markers)
		}
		if text, _ := os.ReadFile(markers[0]); !strings.Contains(string(text), "refused") {
			t.Fatalf("%s: the marker does not say the run was refused: %q", helper, text)
		}
	}
}

// A run that fails after its first attempt started may have spent a paid session: resume does not
// start it again. Its .started marker stays and says why, its state stays for the owner to look
// at, and removing the marker lets it run again. A recorded run leaves no marker.
func TestResumeDoesNotStartARunThatStartedAgain(t *testing.T) {
	src, pre, fix := repo(t)
	m := smoke(t, pre, fix)
	paths := m.Tasks[1].Checks[0].Paths
	m.Tasks[1].Checks[0].Paths = []string{"none/*.txt"}
	o := options(t, m, src, 8)
	err := runner.Execute(context.Background(), o)
	if err == nil || !strings.Contains(err.Error(), "changes no file matching") {
		t.Fatalf("err %v", err)
	}
	markers, _ := filepath.Glob(filepath.Join(o.RecordsDir, "*.started"))
	if len(markers) != 1 {
		t.Fatalf("markers %v", markers)
	}
	marker := markers[0]
	id := strings.TrimSuffix(filepath.Base(marker), ".started")
	if text, _ := os.ReadFile(marker); !strings.Contains(string(text), "changes no file matching") {
		t.Fatalf("the marker does not say why: %q", text)
	}
	look := filepath.Join(o.WorkDir, id, "state", "look")
	write(t, look, "the owner's note")
	m.Tasks[1].Checks[0].Paths = paths
	log := &bytes.Buffer{}
	o.Log = log
	err = runner.Execute(context.Background(), o)
	if err == nil || !strings.Contains(err.Error(), id) || !strings.Contains(err.Error(), ".started") {
		t.Fatalf("err %v", err)
	}
	if !strings.Contains(log.String(), "run "+id+": started before and never recorded") {
		t.Fatalf("log:\n%s", log)
	}
	if _, err := os.Stat(look); err != nil {
		t.Fatal("the started run was run again")
	}
	recs, _ := record.ReadDir(o.RecordsDir)
	if markers, _ := filepath.Glob(filepath.Join(o.RecordsDir, "*.started")); len(recs) != 7 || len(markers) != 1 {
		t.Fatalf("%d records, markers %v", len(recs), markers)
	}
	if err := os.Remove(marker); err != nil {
		t.Fatal(err)
	}
	if err := runner.Execute(context.Background(), o); err != nil {
		t.Fatal(err)
	}
	if markers, _ := filepath.Glob(filepath.Join(o.RecordsDir, "*.started")); len(markers) != 0 {
		t.Fatalf("markers left %v", markers)
	}
}

// A run that meets the plan's usage limit is not a task failure: the execution stops at once with
// no record for it and no retry, its workspace goes, and instead of the .started marker that would
// keep resume from starting it again it leaves a .limited note. Resume runs it again, and its
// record clears the note.
func TestThePlansLimitStopsTheExecutionAndResumeRunsItAgain(t *testing.T) {
	src, pre, fix := repo(t)
	for _, shape := range []string{"result", "stderr"} {
		m := smoke(t, pre, fix)
		o := options(t, m, src, 8)
		where := filepath.Join(t.TempDir(), "where.txt")
		o.Fake.Env = []string{"BENCH_TEST_HELPER=agent-limit", "BENCH_TEST_LIMIT=" + shape, "BENCH_TEST_WHERE=" + where}
		err := runner.Execute(context.Background(), o)
		if err == nil || !strings.Contains(err.Error(), "usage limit") || !strings.Contains(err.Error(), "again") {
			t.Fatalf("%s: err %v", shape, err)
		}
		recs, _ := record.ReadDir(o.RecordsDir)
		started, _ := filepath.Glob(filepath.Join(o.RecordsDir, "*.started"))
		limited, _ := filepath.Glob(filepath.Join(o.RecordsDir, "*.limited"))
		if len(recs) != 0 || len(started) != 0 || len(limited) != 1 {
			t.Fatalf("%s: %d records, started %v, limited %v", shape, len(recs), started, limited)
		}
		id := strings.TrimSuffix(filepath.Base(limited[0]), ".limited")
		if text, _ := os.ReadFile(limited[0]); !strings.Contains(string(text), "usage limit") {
			t.Fatalf("%s: the note does not say why: %q", shape, text)
		}
		if _, err := os.Stat(filepath.Join(o.WorkDir, id, "state", "attempt-2.jsonl")); err == nil {
			t.Fatalf("%s: the limit was retried", shape)
		}
		ws, _ := os.ReadFile(where)
		if _, err := os.Stat(string(ws)); len(ws) == 0 || err == nil {
			t.Fatalf("%s: the workspace %q was left behind", shape, ws)
		}
		o.Fake.Env = []string{"BENCH_TEST_HELPER=agent"}
		if err := runner.Execute(context.Background(), o); err != nil {
			t.Fatalf("%s: resume: %v", shape, err)
		}
		recs, _ = record.ReadDir(o.RecordsDir)
		limited, _ = filepath.Glob(filepath.Join(o.RecordsDir, "*.limited"))
		if len(recs) != 8 || len(limited) != 0 {
			t.Fatalf("%s: after resume %d records, limited %v", shape, len(recs), limited)
		}
	}
}

// A refused login is not a task failure: the execution stops at once with no record, retry or
// marker, and resume runs the run again without counting a limit restart.
func TestARefusedLoginStopsTheExecutionAndResumeRunsItAgain(t *testing.T) {
	src, pre, fix := repo(t)
	for _, when := range []string{"first", "later", "second"} {
		o := options(t, smoke(t, pre, fix), src, 8)
		o.Fake.Env = []string{"BENCH_TEST_HELPER=agent-login", "BENCH_TEST_LOGIN=" + when}
		err := runner.Execute(context.Background(), o)
		if !errors.Is(err, runner.ErrLogin) || errors.Is(err, runner.ErrPlanLimit) || !strings.Contains(err.Error(), "Failed to authenticate") ||
			!strings.Contains(err.Error(), "sign in") || !strings.Contains(err.Error(), "same command again") {
			t.Fatalf("%s: err %v", when, err)
		}
		recs, _ := record.ReadDir(o.RecordsDir)
		notes, _ := filepath.Glob(filepath.Join(o.RecordsDir, "*.*ed"))
		if len(recs) != 0 || len(notes) != 0 {
			t.Fatalf("%s: %d records, notes %v", when, len(recs), notes)
		}
		if retried, _ := filepath.Glob(filepath.Join(o.WorkDir, "*", "state", "attempt-2.jsonl")); len(retried) != 0 && when != "second" {
			t.Fatalf("%s: the refused login was retried: %v", when, retried)
		}
		o.Fake.Env = []string{"BENCH_TEST_HELPER=agent"}
		if err := runner.Execute(context.Background(), o); err != nil {
			t.Fatalf("%s: resume: %v", when, err)
		}
		if recs, _ = record.ReadDir(o.RecordsDir); len(recs) != 8 {
			t.Fatalf("%s: after resume %d records", when, len(recs))
		}
		for _, r := range recs {
			if r.LimitRestarts != 0 {
				t.Errorf("%s: %s counts %d limit restarts", when, r.RunID, r.LimitRestarts)
			}
		}
	}
}

// A refused login between a limit and its restart leaves the limit's note and its count alone.
func TestARefusedLoginKeepsTheLimitNote(t *testing.T) {
	src, pre, fix := repo(t)
	o := options(t, smoke(t, pre, fix), src, 8)
	o.Fake.Env = []string{"BENCH_TEST_HELPER=agent-limit", "BENCH_TEST_WHERE=" + filepath.Join(t.TempDir(), "where.txt")}
	if err := runner.Execute(context.Background(), o); !errors.Is(err, runner.ErrPlanLimit) {
		t.Fatalf("err %v", err)
	}
	limited, _ := filepath.Glob(filepath.Join(o.RecordsDir, "*.limited"))
	if len(limited) != 1 {
		t.Fatalf("limited %v", limited)
	}
	before, _ := os.ReadFile(limited[0])
	o.Fake.Env = []string{"BENCH_TEST_HELPER=agent-login"}
	if err := runner.Execute(context.Background(), o); !errors.Is(err, runner.ErrLogin) {
		t.Fatalf("err %v", err)
	}
	if after, err := os.ReadFile(limited[0]); err != nil || !bytes.Equal(before, after) {
		t.Fatalf("the note changed (%v):\n%s\n%s", err, before, after)
	}
}

// An attempt that outlives its timeout after a refused login is a timeout, and is recorded.
func TestATimedOutAttemptIsNotTakenForARefusedLogin(t *testing.T) {
	src, pre, fix := repo(t)
	m := smoke(t, pre, fix)
	m.Tasks, m.Repeats, m.Budget.MaxRuns = m.Tasks[:1], 1, 2
	m.Execution.TimeoutSeconds, m.Execution.MaxAttempts = 5, 1
	o := options(t, m, src, 2)
	o.Fake.Env = []string{"BENCH_TEST_HELPER=agent-login", "BENCH_TEST_LOGIN=hang"}
	if err := runner.Execute(context.Background(), o); err != nil {
		t.Fatal(err)
	}
	if recs, _ := record.ReadDir(o.RecordsDir); len(recs) != 2 || len(recs[0].Attempts) != 1 || !recs[0].Attempts[0].TimedOut {
		t.Fatalf("%+v", recs)
	}
}

// An interruption after a refused login stays one: the run keeps its marker.
func TestAnInterruptedAttemptIsNotTakenForARefusedLogin(t *testing.T) {
	src, pre, fix := repo(t)
	o := options(t, smoke(t, pre, fix), src, 8)
	where := filepath.Join(t.TempDir(), "where.txt")
	o.Fake.Env = []string{"BENCH_TEST_HELPER=agent-login", "BENCH_TEST_LOGIN=hang", "BENCH_TEST_WHERE=" + where}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		for ctx.Err() == nil {
			if _, err := os.Stat(where); err == nil {
				cancel()
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
	}()
	if err := runner.Execute(ctx, o); !errors.Is(err, context.Canceled) || errors.Is(err, runner.ErrLogin) {
		t.Fatalf("err %v", err)
	}
	recs, _ := record.ReadDir(o.RecordsDir)
	if started, _ := filepath.Glob(filepath.Join(o.RecordsDir, "*.started")); len(started) != 1 || len(recs) != 0 {
		t.Fatalf("started %v, %d records", started, len(recs))
	}
}

// The stderr of an attempt that completed is not read for a limit: the CLI got past it.
func TestACompletedAttemptIsNotReadForALimit(t *testing.T) {
	src, pre, fix := repo(t)
	m := smoke(t, pre, fix)
	o := options(t, m, src, 8)
	o.Fake.Env = []string{"BENCH_TEST_HELPER=agent-stderr-ok"}
	if err := runner.Execute(context.Background(), o); err != nil {
		t.Fatal(err)
	}
	if recs, _ := record.ReadDir(o.RecordsDir); len(recs) != 8 {
		t.Fatalf("%d records", len(recs))
	}
}

// Keep the count until a restart records its result, even when that restart is interrupted.
func TestARunStartedAgainAfterALimitKeepsItsNote(t *testing.T) {
	src, pre, fix := repo(t)
	m := smoke(t, pre, fix)
	o := options(t, m, src, 8)
	o.Fake.Env = []string{"BENCH_TEST_HELPER=agent-limit", "BENCH_TEST_WHERE=" + filepath.Join(t.TempDir(), "where.txt")}
	if err := runner.Execute(context.Background(), o); !errors.Is(err, runner.ErrPlanLimit) {
		t.Fatalf("err %v", err)
	}
	o.Fake.Env = []string{"BENCH_TEST_HELPER=agent-billing"}
	if err := runner.Execute(context.Background(), o); err == nil || !strings.Contains(err.Error(), "apiKeySource") {
		t.Fatalf("err %v", err)
	}
	started, _ := filepath.Glob(filepath.Join(o.RecordsDir, "*.started"))
	limited, _ := filepath.Glob(filepath.Join(o.RecordsDir, "*.limited"))
	if len(started) != 1 || len(limited) != 1 {
		t.Fatalf("started %v, limited %v", started, limited)
	}
	id := strings.TrimSuffix(filepath.Base(limited[0]), ".limited")
	if err := os.Remove(started[0]); err != nil {
		t.Fatal(err)
	}
	o.Fake.Env = []string{"BENCH_TEST_HELPER=agent"}
	if err := runner.Execute(context.Background(), o); err != nil {
		t.Fatal(err)
	}
	recs, err := record.ReadDir(o.RecordsDir)
	if err != nil || len(recs) != 8 {
		t.Fatalf("records %d, err %v", len(recs), err)
	}
	for _, r := range recs {
		if r.RunID == id && r.LimitRestarts != 1 {
			t.Errorf("restart lost count after interruption: %d", r.LimitRestarts)
		}
	}
	if _, err := os.Stat(limited[0]); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("note after recording: %v", err)
	}
}

// An attempt that outlives timeout_seconds is a timeout, not the plan's limit, even when the last
// thing its CLI printed was a retried overload: it is recorded, and no .limited note is left.
func TestATimedOutAttemptIsNotTakenForALimit(t *testing.T) {
	src, pre, fix := repo(t)
	m := smoke(t, pre, fix)
	m.Tasks, m.Repeats, m.Budget.MaxRuns = m.Tasks[:1], 1, 2
	// Long enough for the index step under the race detector; the worker hangs until it is killed.
	m.Execution.TimeoutSeconds, m.Execution.MaxAttempts = 5, 1
	o := options(t, m, src, 2)
	o.Fake.Env = []string{"BENCH_TEST_HELPER=agent-retry-hang"}
	if err := runner.Execute(context.Background(), o); err != nil {
		t.Fatal(err)
	}
	recs, _ := record.ReadDir(o.RecordsDir)
	limited, _ := filepath.Glob(filepath.Join(o.RecordsDir, "*.limited"))
	if len(recs) != 2 || len(limited) != 0 || len(recs[0].Attempts) != 1 || !recs[0].Attempts[0].TimedOut {
		t.Fatalf("%d records, limited %v, %+v", len(recs), limited, recs)
	}
}

// An interruption is not a limit, even when the interrupted CLI had named one: the run keeps its
// .started marker and gets no .limited note.
func TestAnInterruptedAttemptIsNotTakenForALimit(t *testing.T) {
	src, pre, fix := repo(t)
	m := smoke(t, pre, fix)
	o := options(t, m, src, 8)
	where := filepath.Join(t.TempDir(), "where.txt")
	o.Fake.Env = []string{"BENCH_TEST_HELPER=agent-limit-hang", "BENCH_TEST_WHERE=" + where}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		for ctx.Err() == nil {
			if _, err := os.Stat(where); err == nil {
				cancel()
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
	}()
	err := runner.Execute(ctx, o)
	if !errors.Is(err, context.Canceled) || errors.Is(err, runner.ErrPlanLimit) {
		t.Fatalf("err %v", err)
	}
	started, _ := filepath.Glob(filepath.Join(o.RecordsDir, "*.started"))
	limited, _ := filepath.Glob(filepath.Join(o.RecordsDir, "*.limited"))
	if len(started) != 1 || len(limited) != 0 {
		t.Fatalf("started %v, limited %v", started, limited)
	}
}

// An interrupted execution (Ctrl-C cancels the context) writes no record for a run it did not
// finish: before the first run nothing at all, and during a run only the marker, which says why.
func TestACancelledExecutionWritesNoRecord(t *testing.T) {
	src, pre, fix := repo(t)
	m := smoke(t, pre, fix)
	o := options(t, m, src, 8)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err := runner.Execute(ctx, o)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err %v", err)
	}
	recs, _ := record.ReadDir(o.RecordsDir)
	markers, _ := filepath.Glob(filepath.Join(o.RecordsDir, "*.started"))
	if len(recs) != 0 || len(markers) != 0 {
		t.Fatalf("cancelled before the first run: %d records, markers %v", len(recs), markers)
	}

	o = options(t, m, src, 8)
	where := filepath.Join(t.TempDir(), "where.txt")
	o.Fake.Env = []string{"BENCH_TEST_HELPER=agent-hang", "BENCH_TEST_WHERE=" + where}
	ctx, cancel = context.WithCancel(context.Background())
	defer cancel()
	go func() {
		for ctx.Err() == nil {
			if _, err := os.Stat(where); err == nil {
				cancel()
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
	}()
	start := time.Now()
	err = runner.Execute(ctx, o)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err %v", err)
	}
	if d := time.Since(start); d > 15*time.Second {
		t.Fatalf("the agent was not stopped (%s)", d)
	}
	recs, _ = record.ReadDir(o.RecordsDir)
	markers, _ = filepath.Glob(filepath.Join(o.RecordsDir, "*.started"))
	if len(recs) != 0 || len(markers) != 1 {
		t.Fatalf("cancelled during a run: %d records, markers %v", len(recs), markers)
	}
	if text, _ := os.ReadFile(markers[0]); !strings.Contains(string(text), "context canceled") {
		t.Fatalf("the marker does not say why: %q", text)
	}
}

// The fix's files laid over the workspace for a fix-tests check are taken back after it, added
// ones removed and replaced ones restored: a later check, and a kept workspace, see the worker's
// tree, never the fix.
func TestTheFixOverlayIsTakenBackAfterItsCheck(t *testing.T) {
	src, pre, fix := repo(t)
	m := smoke(t, pre, fix)
	self, _ := os.Executable()
	m.Tasks[1].Checks[0].Paths = []string{"*.go"}
	m.Tasks[1].Checks = append(m.Tasks[1].Checks, manifest.Check{ID: "worker-tree", Type: manifest.CheckCommand,
		Command: []string{self, "bench-helper-worker-tree"}, Needs: []string{"go"}})
	o := options(t, m, src, 8)
	if err := runner.Execute(context.Background(), o); err != nil {
		t.Fatal(err)
	}
	recs, _ := record.ReadDir(o.RecordsDir)
	for _, id := range []string{"t01.none.fake.r1", "t01.adamap.fake.r2"} {
		r := benchtest.Find(recs, id)
		if len(r.Checks) != 2 || !r.Checks[0].Passed || !r.Checks[1].Passed {
			t.Fatalf("%s: checks %+v", id, r.Checks)
		}
	}
}

// A kept workspace stays where every later worker can reach it, so a plan with a fix-tests check
// cannot keep them: the execution refuses before any workspace is made.
func TestKeepIsRefusedWithAFixTestsCheck(t *testing.T) {
	src, pre, fix := repo(t)
	m := smoke(t, pre, fix)
	o := options(t, m, src, 8)
	o.Keep = true
	err := runner.Execute(context.Background(), o)
	if err == nil || !strings.Contains(err.Error(), "--keep") || !strings.Contains(err.Error(), m.Tasks[1].ID) {
		t.Fatalf("err %v", err)
	}
	if _, err := os.Stat(o.WorkDir); err == nil {
		t.Fatal("a workspace was made")
	}
}

// A worker that links the fix's test file, or the directory it goes in, to somewhere else must not
// make the overlay write the fix there: it is refused, and nothing is written outside the workspace.
func TestTheFixOverlayRefusesALinkOutOfTheWorkspace(t *testing.T) {
	src, pre, fix := repo(t)
	// A fix whose test file sits in a directory of its own.
	gitIn(t, src, "checkout", "-q", "-b", "linked", pre)
	if err := os.Mkdir(filepath.Join(src, "tests"), 0o755); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(src, "tests", "x_test.go"), "package tests\n")
	gitIn(t, src, "add", ".")
	gitIn(t, src, "commit", "-q", "-m", "fix with a directory")
	fix = gitIn(t, src, "rev-parse", "HEAD")
	for _, mode := range []string{"file", "dir"} {
		probe := filepath.Join(t.TempDir(), "probe")
		if err := os.Symlink(t.TempDir(), probe); err != nil && (mode == "file" || linkDir(t.TempDir(), probe) != nil) {
			t.Logf("%s: links are not available: %v", mode, err)
			continue
		}
		m := smoke(t, pre, fix)
		m.Tasks[1].Checks[0].Paths = []string{"tests/*_test.go"}
		o := options(t, m, src, 8)
		out := t.TempDir()
		o.Fake.Env = []string{"BENCH_TEST_HELPER=agent-symlink", "BENCH_TEST_OUT=" + out, "BENCH_TEST_MODE=" + mode}
		err := runner.Execute(context.Background(), o)
		if err != nil {
			t.Fatalf("%s: err %v", mode, err)
		}
		recs, err := record.ReadDir(o.RecordsDir)
		if err != nil || len(recs) != 8 {
			t.Fatalf("%s: records %d, error %v", mode, len(recs), err)
		}
		for _, id := range []string{"t01.none.fake.r1", "t01.adamap.fake.r2"} {
			r := benchtest.Find(recs, id)
			if len(r.Checks) != 1 || r.Checks[0].Passed || r.Checks[0].Exit != nil || !strings.Contains(r.Checks[0].Output, "tests/x_test.go") {
				t.Fatalf("%s: %s checks %+v", mode, id, r.Checks)
			}
		}
		if left, _ := os.ReadDir(out); len(left) != 0 {
			t.Fatalf("%s: the fix was written outside the workspace: %v", mode, left)
		}
	}
}

// An execution cancelled during an attempt stops there: the steps after the attempts (putting a
// committed HEAD back, the fingerprint, the checks) do not touch a tree the interruption cut short.
func TestACancelledAttemptStopsBeforeTheGradingSteps(t *testing.T) {
	src, pre, fix := repo(t)
	m := smoke(t, pre, fix)
	m.Tasks[1].Checks[0].Type = manifest.CheckCommand // --keep refuses a fix-tests check
	o := options(t, m, src, 8)
	o.Keep = true
	where := filepath.Join(t.TempDir(), "where.txt")
	o.Fake.Env = []string{"BENCH_TEST_HELPER=agent-commit-hang", "BENCH_TEST_WHERE=" + where}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		for ctx.Err() == nil {
			if _, err := os.Stat(where); err == nil {
				cancel()
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
	}()
	if err := runner.Execute(ctx, o); !errors.Is(err, context.Canceled) {
		t.Fatalf("err %v", err)
	}
	data, err := os.ReadFile(where)
	if err != nil {
		t.Fatal(err)
	}
	ws := strings.TrimSpace(strings.SplitN(string(data), "\n", 2)[0])
	defer os.RemoveAll(filepath.Dir(ws))
	if head := gitIn(t, ws, "rev-parse", "HEAD"); head == pre {
		t.Fatal("HEAD was put back after the attempt was cancelled")
	}
	recs, _ := record.ReadDir(o.RecordsDir)
	markers, _ := filepath.Glob(filepath.Join(o.RecordsDir, "*.started"))
	if len(recs) != 0 || len(markers) != 1 {
		t.Fatalf("%d records, markers %v", len(recs), markers)
	}
}

// Keep the accumulated limit count in the note until the record can carry it.
func TestARestartAfterALimitIsCountedInTheRecord(t *testing.T) {
	src, pre, fix := repo(t)
	m := smoke(t, pre, fix)
	o := options(t, m, src, 8)
	where := filepath.Join(t.TempDir(), "where.txt")
	for i := 0; i < 2; i++ {
		o.Fake.Env = []string{"BENCH_TEST_HELPER=agent-limit", "BENCH_TEST_WHERE=" + where}
		if err := runner.Execute(context.Background(), o); !errors.Is(err, runner.ErrPlanLimit) {
			t.Fatalf("limit %d: err %v", i+1, err)
		}
	}
	limited, _ := filepath.Glob(filepath.Join(o.RecordsDir, "*.limited"))
	if len(limited) != 1 {
		t.Fatalf("limited %v", limited)
	}
	id := strings.TrimSuffix(filepath.Base(limited[0]), ".limited")
	o.Fake.Env = []string{"BENCH_TEST_HELPER=agent"}
	if err := runner.Execute(context.Background(), o); err != nil {
		t.Fatal(err)
	}
	recs, _ := record.ReadDir(o.RecordsDir)
	if len(recs) != 8 {
		t.Fatalf("%d records", len(recs))
	}
	for _, r := range recs {
		want := 0
		if r.RunID == id {
			want = 2
		}
		if r.LimitRestarts != want {
			t.Errorf("%s: limit_restarts %d, want %d", r.RunID, r.LimitRestarts, want)
		}
	}
}

// A session whose plan's meter shows overage in use is spending beyond the plan: the CLI is killed,
// no record is written, the execution stops, and the .started marker stays, so resume does not run
// it again on its own.
func TestOverageStopsTheExecutionAndKeepsTheMarker(t *testing.T) {
	src, pre, fix := repo(t)
	m := smoke(t, pre, fix)
	o := options(t, m, src, 8)
	o.Fake.Env = []string{"BENCH_TEST_HELPER=agent-overage"}
	start := time.Now()
	err := runner.Execute(context.Background(), o)
	if !errors.Is(err, runner.ErrOverage) || errors.Is(err, runner.ErrPlanLimit) || !strings.Contains(err.Error(), "overage") {
		t.Fatalf("err %v", err)
	}
	if d := time.Since(start); d > 15*time.Second {
		t.Fatalf("the CLI was not stopped (%s)", d)
	}
	recs, _ := record.ReadDir(o.RecordsDir)
	started, _ := filepath.Glob(filepath.Join(o.RecordsDir, "*.started"))
	limited, _ := filepath.Glob(filepath.Join(o.RecordsDir, "*.limited"))
	if len(recs) != 0 || len(started) != 1 || len(limited) != 0 {
		t.Fatalf("%d records, started %v, limited %v", len(recs), started, limited)
	}
	if text, _ := os.ReadFile(started[0]); !strings.Contains(string(text), "overage") {
		t.Fatalf("the marker does not say why: %q", text)
	}
	o.Fake.Env = []string{"BENCH_TEST_HELPER=agent"}
	if err := runner.Execute(context.Background(), o); err == nil || !strings.Contains(err.Error(), ".started") {
		t.Fatalf("resume: err %v", err)
	}
	if recs, _ := record.ReadDir(o.RecordsDir); len(recs) != 7 {
		t.Fatalf("resume: %d records", len(recs))
	}
}

// A rate_limit_event whose status is "rejected" is the plan refusing the request: the plan's
// limit. The CLI is stopped, no record is written, the run leaves a .limited note and no marker,
// and resume runs it again.
func TestARejectedMeterIsThePlansLimit(t *testing.T) {
	src, pre, fix := repo(t)
	m := smoke(t, pre, fix)
	o := options(t, m, src, 8)
	o.Fake.Env = []string{"BENCH_TEST_HELPER=agent-rejected"}
	start := time.Now()
	err := runner.Execute(context.Background(), o)
	if !errors.Is(err, runner.ErrPlanLimit) || !strings.Contains(err.Error(), "rejected") || !strings.Contains(err.Error(), "again") {
		t.Fatalf("err %v", err)
	}
	if d := time.Since(start); d > 15*time.Second {
		t.Fatalf("the CLI was not stopped (%s)", d)
	}
	recs, _ := record.ReadDir(o.RecordsDir)
	started, _ := filepath.Glob(filepath.Join(o.RecordsDir, "*.started"))
	limited, _ := filepath.Glob(filepath.Join(o.RecordsDir, "*.limited"))
	if len(recs) != 0 || len(started) != 0 || len(limited) != 1 {
		t.Fatalf("%d records, started %v, limited %v", len(recs), started, limited)
	}
	o.Fake.Env = []string{"BENCH_TEST_HELPER=agent"}
	if err := runner.Execute(context.Background(), o); err != nil {
		t.Fatalf("resume: %v", err)
	}
	if recs, _ := record.ReadDir(o.RecordsDir); len(recs) != 8 {
		t.Fatalf("resume: %d records", len(recs))
	}
}

// meterEnv is the fake agent whose meter's five_hour window rises by step with each session and
// resets at resets (Unix seconds).
func meterEnv(t *testing.T, step float64, resets int64) []string {
	return []string{"BENCH_TEST_HELPER=agent-meter", "BENCH_TEST_COUNT=" + filepath.Join(t.TempDir(), "count"),
		"BENCH_TEST_STEP=" + strconv.FormatFloat(step, 'f', -1, 64), "BENCH_TEST_RESETS=" + strconv.FormatInt(resets, 10)}
}

// Each record keeps the last reading of every plan window its sessions' meter gave.
func TestARecordKeepsThePlansMeter(t *testing.T) {
	src, pre, fix := repo(t)
	m := smoke(t, pre, fix)
	o := options(t, m, src, 8)
	resets := time.Now().Add(time.Hour).Unix()
	o.Fake.Env = meterEnv(t, 0.01, resets)
	if err := runner.Execute(context.Background(), o); err != nil {
		t.Fatalf("%v\nlog:\n%s", err, o.Log)
	}
	recs, _ := record.ReadDir(o.RecordsDir)
	if len(recs) != 8 {
		t.Fatalf("%d records", len(recs))
	}
	seen := map[float64]bool{}
	for _, r := range recs {
		five, week := r.PlanMeter["five_hour"], r.PlanMeter["seven_day"]
		if _, err := time.Parse(time.RFC3339Nano, five.ObservedAt); err != nil {
			t.Fatalf("missing reading timestamp: %+v", five)
		}
		if len(r.PlanMeter) != 2 || five.Utilization <= 0 || five.Utilization > 0.08+1e-9 || five.ResetsAt != resets || week.Utilization != 0.1 || week.ResetsAt != resets {
			t.Fatalf("%s: meter %+v", r.RunID, r.PlanMeter)
		}
		seen[five.Utilization] = true
	}
	if len(seen) != 8 {
		t.Fatalf("the records do not keep their own run's reading: %v", seen)
	}
}

// Before each run the runner reads the plan's meter as the execution's runs left it (the records
// included): a window at or above the plan reserve that has not reset yet stops the execution
// cleanly, with no record and no marker for the run it did not start. Resume stops there again
// until the window resets, then goes on.
func TestThePlanReserveStopsBeforeTheNextRun(t *testing.T) {
	src, pre, fix := repo(t)
	m := smoke(t, pre, fix)
	o := options(t, m, src, 8)
	resets := time.Now().Add(time.Hour).Unix()
	o.Fake.Env = meterEnv(t, 0.3, resets)
	count := strings.TrimPrefix(o.Fake.Env[1], "BENCH_TEST_COUNT=")
	err := runner.Execute(context.Background(), o)
	local := time.Unix(resets, 0).Local().Format("2006-01-02 15:04")
	if !errors.Is(err, runner.ErrPlanReserve) || !strings.Contains(err.Error(), "five_hour") || !strings.Contains(err.Error(), "90%") ||
		!strings.Contains(err.Error(), "80%") || !strings.Contains(err.Error(), local) {
		t.Fatalf("err %v", err)
	}
	stopped := func(when string, want int) {
		t.Helper()
		recs, _ := record.ReadDir(o.RecordsDir)
		started, _ := filepath.Glob(filepath.Join(o.RecordsDir, "*.started"))
		limited, _ := filepath.Glob(filepath.Join(o.RecordsDir, "*.limited"))
		if len(recs) != want || len(started) != 0 || len(limited) != 0 {
			t.Fatalf("%s: %d records, started %v, limited %v", when, len(recs), started, limited)
		}
	}
	// 0.3, 0.6, 0.9: the third run's reading stops the fourth.
	stopped("first", 3)
	if err := runner.Execute(context.Background(), o); !errors.Is(err, runner.ErrPlanReserve) {
		t.Fatalf("resume before the reset: err %v", err)
	}
	stopped("resume before the reset", 3)
	if n, _ := os.ReadFile(count); string(n) != "3" {
		t.Fatalf("a session was started before the reset: count %q", n)
	}
	o.Now = func() time.Time { return time.Unix(resets+60, 0) }
	if err := runner.Execute(context.Background(), o); err != nil {
		t.Fatalf("resume after the reset: %v", err)
	}
	stopped("resume after the reset", 8)
}

// A reading at the reserve whose window has reset already does not stop anything; the manifest's
// own reserve is the one in force.
func TestThePlanReserveIgnoresAResetWindowAndFollowsTheManifest(t *testing.T) {
	src, pre, fix := repo(t)
	m := smoke(t, pre, fix)
	o := options(t, m, src, 8)
	o.Fake.Env = meterEnv(t, 0.3, time.Now().Add(-time.Minute).Unix())
	if err := runner.Execute(context.Background(), o); err != nil {
		t.Fatalf("a reset window: %v", err)
	}
	m = smoke(t, pre, fix)
	half := 0.5
	m.Execution.PlanReserve = &half
	o = options(t, m, src, 8)
	o.Fake.Env = meterEnv(t, 0.2, time.Now().Add(time.Hour).Unix())
	err := runner.Execute(context.Background(), o)
	if !errors.Is(err, runner.ErrPlanReserve) || !strings.Contains(err.Error(), "60%") || !strings.Contains(err.Error(), "50%") {
		t.Fatalf("reserve 0.5: err %v", err)
	}
	if recs, _ := record.ReadDir(o.RecordsDir); len(recs) != 3 {
		t.Fatalf("reserve 0.5: %d records", len(recs))
	}
}
