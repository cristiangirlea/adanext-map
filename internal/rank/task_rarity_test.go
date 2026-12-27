package rank

import (
	"math"
	"reflect"
	"slices"
	"testing"
)

func TestTaskCommonExactNamesDoNotDisplaceSpecificReference(t *testing.T) {
	const target = "snapshot/parse/index/resolve.go"
	idx := build(
		file{path: "a.go", defs: []string{"Parse", "Index", "Resolve"}},
		file{path: target, defs: []string{"RecoverSnapshot", "SnapshotState", "SnapshotData"}},
		file{path: "b.go", defs: []string{"ParseIndexResolveRequest", "RequestAux", "RequestHelp"}},
		file{path: "c.go", defs: []string{"ParseIndexResolveResponse", "ResponseAux", "ResponseHelp"}},
		file{path: "d.go", defs: []string{"ParseIndexResolveConfig", "ConfigAux", "ConfigHelp"}},
	)
	for _, specific := range []string{"RecoverSnapshot", target, `snapshot\parse\index\resolve.go`} {
		concise := Rank(idx, Words("parse index resolve "+specific))
		noisy := Rank(idx, Words("please parse index resolve "+specific+" absentword"))
		if !reflect.DeepEqual(concise, noisy) {
			t.Errorf("unmatched filler changed %q ranking", specific)
		}
		if concise.Matched != len(idx.Documents) || concise.Files[0].Path != target {
			t.Errorf("%q: matched %d, order %v", specific, concise.Matched, paths(concise))
			continue
		}
		budget := Tokens(Text([]File{concise.Files[0]}))
		got := Fit(concise.Files, budget)
		if !slices.Contains(paths(Ranking{Files: got}), target) || Tokens(Text(got)) > budget {
			t.Errorf("%q: target not fitted in %d tokens: %q", specific, budget, Text(got))
		}
	}
}

func TestTaskExactGroupSharesDiscountByAllMatchingFiles(t *testing.T) {
	idx := build(
		file{path: "src/target.go", defs: []string{"OpenTarget"}},
		file{path: "b.go", defs: []string{"src/target.go"}},
		file{path: "archive/src/target.go", defs: []string{"ArchiveTarget"}},
		file{path: "d.go", defs: []string{"Other"}},
	)
	personal, matched := newGraph(idx).personalise(idx, Words("src/target.go Other"))
	// The first term matches three documents, two exactly. Its exact group
	// shares 2/3 total bonus; no file gets the group's entire weight.
	want := []float64{2.0 / 3, 2.0 / 3, 1.0 / 3, 3}
	if matched != len(want) || len(personal) != len(want) {
		t.Fatalf("matched %d, personal %v", matched, personal)
	}
	for i, w := range want {
		if math.Abs(personal[i]-w) > 1e-12 {
			t.Errorf("document %d weight %v, want %v", i, personal[i], w)
		}
	}
}

func TestTaskRelativePathSeparatorsAndQualifiedSymbolNames(t *testing.T) {
	idx := build(file{path: "lib/worker.go", defs: []string{"Worker"}}, file{path: "lib/queue.go", defs: []string{`App\Queue`}}, file{path: "misc.go", defs: []string{"Misc"}})
	slash := Rank(idx, Words("lib/worker.go Misc"))
	backslash := Rank(idx, Words(`lib\worker.go Misc`))
	if slash.Matched != 2 || !reflect.DeepEqual(slash, backslash) {
		t.Errorf("slash paths %v and %v (matches %d and %d)", paths(slash), paths(backslash), slash.Matched, backslash.Matched)
	}
	qualified := Rank(idx, Words(`App\Queue`))
	if qualified.Matched != 1 || qualified.Files[0].Path != "lib/queue.go" {
		t.Errorf("qualified symbol lost: %v, matched %d", paths(qualified), qualified.Matched)
	}
}
