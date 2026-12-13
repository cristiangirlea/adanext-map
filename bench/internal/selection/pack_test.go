package selection

import (
	"fmt"
	"maps"
	"reflect"
	"strings"
	"testing"

	"github.com/cristiangirlea/adanext-map/internal/pack"
	"github.com/cristiangirlea/adanext-map/internal/rank"
)

// Score only bytes actually rendered. The selector never sees the oracle.
func TestPack(t *testing.T) {
	tasks, err := requests(read(t, "tasks.json"))
	if err != nil || len(tasks) != len(answers) {
		t.Fatalf("unpaired prompts and answers: %v", err)
	}
	src := snapshot(t)
	idx, err := index(src)
	if err != nil {
		t.Fatal(err)
	}
	var report strings.Builder
	report.WriteString("| Task | Budget | Used | Files | Symbols | Evidence | Expected | Observed | Pass |\n")
	report.WriteString("|---|---:|---:|---:|---:|---:|---|---|---|\n")
	for i, req := range tasks {
		live := maps.Clone(src)
		if i == 5 {
			live["cancel.go"] = strings.Replace(src["cancel.go"], "func ", "// A later edit.\nfunc ", 1)
		}
		run := func() pack.Result {
			return pack.Select(idx, sourceRevision, live, pack.Request{Task: req.Task, Tokens: req.Tokens, Bytes: 4 * req.Tokens})
		}
		p := run()
		if !reflect.DeepEqual(p, run()) || rank.Tokens(p.Rendered) > req.Tokens {
			t.Fatalf("task %d: inconsistent or over budget", i+1)
		}
		got := result{revision: p.Revision, status: p.Status, reason: p.Reason}
		for _, x := range p.Items {
			got.items = append(got.items, item{x.Path, x.ID, x.First, p.Rendered[x.Start:x.End]})
		}
		want := answers[i]
		hits, pass := score(live, got, want)
		cell := func(n int) string {
			if len(want.required) == 0 {
				return "—"
			}
			return fmt.Sprintf("%d/%d", n, len(want.required))
		}
		fmt.Fprintf(&report, "| %d | %d | %d | %s | %s | %s | %s | %s | %t |\n", i+1, req.Tokens, rank.Tokens(p.Rendered), cell(hits.files), cell(hits.symbols), cell(hits.evidence), want.status, got.status, pass)
		t.Logf("Task %d\n%s", i+1, p.Rendered)
		if !pass || len(p.Items) != len(want.required) {
			t.Errorf("task %d: unexpected result %+v", i+1, got)
		}
	}
	t.Logf("\n%s", report.String())
	if report.String() != string(read(t, "pack.md")) {
		t.Error("pack results changed")
	}
}
