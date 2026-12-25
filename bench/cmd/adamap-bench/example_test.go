package main

import (
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/cristiangirlea/adanext-map/bench/internal/manifest"
)

// The example manifest and its candidate tasks are complete except for what the owner decides:
// every issue blocks a run (an unpinned identity, a candidate task), none is structural.
func TestTheExampleManifestHasOnlyOwnerBlockers(t *testing.T) {
	m, err := manifest.Load("../../manifest.example.json")
	if err != nil {
		t.Fatal(err)
	}
	if len(m.Tasks) < 10 || m.PlannedRuns() != m.Budget.MaxRuns {
		t.Fatalf("%d tasks, %d planned runs, budget %d", len(m.Tasks), m.PlannedRuns(), m.Budget.MaxRuns)
	}
	unpinned, candidates := 0, 0
	for _, i := range m.Validate() {
		switch {
		case !i.Blocker:
			t.Errorf("structural issue: %v", i)
		case strings.Contains(i.Msg, "not pinned"):
			unpinned++
		case strings.Contains(i.Msg, "candidate"):
			candidates++
		default:
			t.Errorf("unexpected blocker: %v", i)
		}
	}
	if candidates != len(m.Tasks) || unpinned == 0 {
		t.Fatalf("%d candidates of %d tasks, %d unpinned identities", candidates, len(m.Tasks), unpinned)
	}
	kinds := map[string]int{}
	repos := map[string]int{}
	for _, task := range m.Tasks {
		kinds[task.Kind]++
		repos[task.Repository.Name]++
		if task.Repository.Name == "cristiangirlea/harness" &&
			(task.Repository.Visibility != "public" || strings.Contains(task.Leakage.Notes, "private repository")) {
			t.Errorf("%s: harness must be recorded as public", task.ID)
		}
		if task.Repository.Visibility == "private" && task.Provenance.Source != "pr" {
			t.Errorf("%s: a private repository's task comes from its PR title and revisions only", task.ID)
		}
	}
	for _, k := range manifest.TaskKinds {
		if kinds[k] == 0 {
			t.Errorf("no %s task", k)
		}
	}
	if repos["cristiangirlea/adanext-map"] == 0 || repos["cristiangirlea/harness"] == 0 {
		t.Errorf("tasks per repository %v", repos)
	}
	code, out, _ := call(nil, "run", "--manifest", "../../manifest.example.json", "--dry-run")
	if code != 0 || !strings.Contains(out, "240 planned runs") {
		t.Fatalf("dry run: exit %d, %.300q", code, out)
	}
}

// A pilot's manifest has no issue at all, and its tasks are the example's candidates as they
// were, approved by the owner: only the status and the approval note differ.
func TestThePilotManifestsAreReadyAndHoldTheApprovedCandidates(t *testing.T) {
	for _, path := range []string{"../../pilot-1.json", "../../pilot-2.json"} {
		t.Run(path, func(t *testing.T) { checkPilot(t, path) })
	}
}

// Pilot 2 is pilot 1 with newer Claude Code and adamap pins and nothing else.
func TestPilot2ChangesOnlyThePins(t *testing.T) {
	old, err := os.ReadFile("../../pilot-1.json")
	if err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile("../../pilot-2.json")
	if err != nil {
		t.Fatal(err)
	}
	want := strings.NewReplacer(
		`"name": "pilot-1"`, `"name": "pilot-2"`,
		"c93f98e1f07f91045691c8055e2c3a1ea1651ca2", "d106f734cea03e643c0987247fe67a6812febf86",
		"(Version 0.0.1-dev)", "(Version 0.1.0)",
		`"version": "2.1.284"`, `"version": "2.1.358"`,
	).Replace(string(old))
	if string(got) != want {
		t.Fatal("pilot-2.json differs from pilot-1.json beyond its name and pins")
	}
}

func checkPilot(t *testing.T, path string) {
	m, err := manifest.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if issues := m.Validate(); len(issues) != 0 {
		t.Fatalf("issues %v", issues)
	}
	if m.Scale != "pilot" || m.PlannedRuns() != 240 || m.Budget.MaxRuns != 240 {
		t.Fatalf("scale %s, %d planned runs, budget %d", m.Scale, m.PlannedRuns(), m.Budget.MaxRuns)
	}
	// The plan reserve is set, not left to the default, so the pilot says what it runs under.
	if r := m.Execution.PlanReserve; r == nil || *r != 0.8 {
		t.Fatalf("plan_reserve %v", r)
	}
	ex, err := manifest.Load("../../manifest.example.json")
	if err != nil {
		t.Fatal(err)
	}
	if len(m.Tasks) != len(ex.Tasks) {
		t.Fatalf("%d tasks, the example has %d", len(m.Tasks), len(ex.Tasks))
	}
	for i, task := range m.Tasks {
		want := ex.Tasks[i]
		if task.Status != "approved" || !strings.HasPrefix(task.Provenance.SelectedBy, want.Provenance.SelectedBy+"; approved by the owner on 2026-10-13") {
			t.Errorf("%s: status %q, selected by %q", task.ID, task.Status, task.Provenance.SelectedBy)
		}
		want.Status, want.Provenance.SelectedBy = task.Status, task.Provenance.SelectedBy
		if !reflect.DeepEqual(task, want) {
			t.Errorf("%s differs from the example's candidate beyond its approval", task.ID)
		}
	}
	code, out, _ := call(nil, "run", "--manifest", path, "--dry-run")
	if code != 0 || !strings.Contains(out, "240 planned runs") || !strings.Contains(out, "manifest: valid") ||
		!strings.Contains(out, "run 240 ") {
		t.Fatalf("dry run: exit %d, %.300q", code, out)
	}
}
