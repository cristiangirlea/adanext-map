package rank

import (
	"reflect"
	"testing"
)

func TestTaskExactMatchFitsFirst(t *testing.T) {
	target := file{path: "vault/key.go", defs: []string{"RotateKey"}}
	idx := build(
		file{path: "archive/vault/key.go", defs: []string{"RotateKeyWrapper"}},
		file{path: "archive/old.go", defs: []string{"WrapOld"}},
		file{path: "archive/new.go", defs: []string{"WrapNew"}},
		target,
	)
	want := Text(Rank(build(target), nil).Files)
	budget := Tokens(want)
	for _, query := range []string{"archive wrap ROTATEKEY", "archive wrap Vault/Key.go"} {
		r := Rank(idx, Words(query))
		if r.Matched != 4 {
			t.Errorf("%q matched %d files, want 4", query, r.Matched)
		}
		if got := Text(Fit(r.Files, budget)); got != want {
			t.Errorf("%q ranked %v, got %q at %d tokens, want %q", query, paths(r), got, budget, want)
		}
		if got := Fit(r.Files, budget-1); len(got) != 0 {
			t.Errorf("%q fit %q below the first symbol's cost", query, Text(got))
		}
	}
}

func TestTaskWeightsByMatchingFiles(t *testing.T) {
	idx := build(
		file{path: "a.go", defs: []string{"ReadHeader", "ReadBody"}},
		file{path: "b.go", defs: []string{"ReadFooter"}},
		file{path: "z.go", defs: []string{"DecodeFrame"}},
	)
	r := Rank(idx, Words("read decode"))
	if r.Files[0].Path != "z.go" || r.Files[1].Rank != r.Files[2].Rank {
		t.Errorf("want rare substring first and common matches tied, got %+v", r.Files)
	}
}

func TestTaskSingleMatchTermKeepsEqualShares(t *testing.T) {
	idx := build(
		file{path: "a.go", defs: []string{"RotateKeyWrapper"}},
		file{path: "z.go", defs: []string{"RotateKey"}},
	)
	plain := Rank(idx, nil)
	for _, query := range []string{"RotateKey", "RotateKey absent"} {
		r := Rank(idx, Words(query))
		if r.Matched != 2 || !reflect.DeepEqual(r.Files, plain.Files) {
			t.Errorf("%q changed equal shares: %+v", query, r)
		}
	}
}

func TestTaskExactMatchStillLiftsDependencies(t *testing.T) {
	idx := build(
		file{path: "vault.go", defs: []string{"RotateKey"}, refs: []string{"Persist"}},
		file{path: "archive.go", defs: []string{"Wrap"}, refs: []string{"Persist"}},
		file{path: "storage.go", defs: []string{"Persist"}},
	)
	r := Rank(idx, Words("archive RotateKey"))
	if r.Matched != 2 || r.Files[0].Path != "storage.go" || r.Files[1].Path != "vault.go" {
		t.Errorf("matched %d, order %v, want shared dependency before both matches, exact first among matches", r.Matched, paths(r))
	}
}
