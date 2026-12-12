package selection

import (
	"bytes"
	"fmt"
	"maps"
	"reflect"
	"strings"
	"testing"

	"github.com/cristiangirlea/adanext-map/internal/rank"
)

func TestInputIsolation(t *testing.T) {
	data := read(t, "tasks.json")
	for _, altered := range [][]byte{
		bytes.Replace(data, []byte("cancelled job"), []byte("jobs/Quota#Cancel()."), 1),
		bytes.Replace(data, []byte(`"tokens":48`), []byte(`"answer":"cancel.go:9","tokens":48`), 1),
		bytes.Replace(data, []byte(`"tokens":48`), []byte(`"tokens":49`), 1),
	} {
		if _, err := requests(altered); err == nil {
			t.Fatal("accepted changed prompts, answers or budgets")
		}
	}
	src := snapshot(t)
	src["fix.patch"] = "future change"
	if _, err := index(src); err == nil {
		t.Fatal("accepted a future patch")
	}
	delete(src, "fix.patch")
	src["cancel.go"] = strings.Replace(src["cancel.go"], `q.Release("")`, "q.Release(id)", 1)
	if _, err := index(src); err == nil {
		t.Fatal("accepted corrected source")
	}
}

func TestRankedMap(t *testing.T) {
	tasks, err := requests(read(t, "tasks.json"))
	if err != nil {
		t.Fatal(err)
	}
	if len(tasks) != len(answers) {
		t.Fatal("unpaired prompts and answers")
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
		live := src
		if i == 5 {
			// Move Cancel after loading the index, keeping the old index in memory.
			live = maps.Clone(src)
			live["cancel.go"] = strings.Replace(src["cancel.go"], "func ", "// A later edit.\nfunc ", 1)
			if revision(live) == sourceRevision {
				t.Fatal("stale case did not move")
			}
		}
		got, text := replay(idx, req)
		if again, repeated := replay(idx, req); repeated != text || !reflect.DeepEqual(again, got) {
			t.Fatalf("task %d: inconsistent replay", i+1)
		}
		if rank.Tokens(text) > req.Tokens {
			t.Fatalf("task %d exceeded budget", i+1)
		}
		want := answers[i]
		hits, pass := score(live, got, want)
		n := len(want.required)
		cell := func(count int) string {
			if n == 0 {
				return "—"
			}
			return fmt.Sprintf("%d/%d", count, n)
		}
		fmt.Fprintf(&report, "| %d | %d | %d | %s | %s | %s | %s | %s | %t |\n", i+1, req.Tokens, rank.Tokens(text), cell(hits.files), cell(hits.symbols), cell(hits.evidence), want.status, got.status, pass)
		t.Logf("Task %d\n%s", i+1, text)
	}
	t.Logf("\n%s", report.String())
	if report.String() != string(read(t, "baseline.md")) {
		t.Error("ranked map baseline changed")
	}
}
