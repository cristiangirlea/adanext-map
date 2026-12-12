// Package selection replays the ranked map on a frozen development set.
// Neither the agent benchmark nor an external indexer runs here.
package selection

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/cristiangirlea/adanext-map/internal/model"
	"github.com/cristiangirlea/adanext-map/internal/rank"
)

const (
	root           = "../../fixtures/pack/"
	sourceRevision = "c91f943783e5f21d6e47763cc66c6024255324c10fc49415faa05ff0e88cf8e1"
	taskRevision   = "3bcaa92fe30667e0a5bdc6ded7bbb6a8bf127b79f817ba834133ebbc7923d6c7"
)

type request struct {
	Task   string
	Tokens int
}

func read(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(root + path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func requests(data []byte) ([]request, error) {
	if fmt.Sprintf("%x", sha256.Sum256(data)) != taskRevision {
		return nil, fmt.Errorf("unapproved prompt or budget")
	}
	var tasks []request
	if err := json.Unmarshal(data, &tasks); err != nil {
		return nil, err
	}
	return tasks, nil
}

type source map[string]string

func snapshot(t *testing.T) source {
	t.Helper()
	src := source{}
	for _, name := range []string{"go.mod", "cancel.go", "cancel_test.go", "notes/notes.go", "quota.go"} {
		src[name] = string(read(t, "jobs/"+name))
	}
	return src
}

func revision(src source) string {
	h := sha256.New()
	for _, path := range slices.Sorted(maps.Keys(src)) {
		fmt.Fprintf(h, "%s%c%s%c", path, 0, src[path], 0)
	}
	return fmt.Sprintf("%x", h.Sum(nil))
}

// A synthetic index of every top-level declaration and cross-file reference
// in this small module. Only the fields consumed by rank are populated.
func index(src source) (*model.Index, error) {
	if revision(src) != sourceRevision {
		return nil, fmt.Errorf("unapproved source snapshot")
	}
	idx := &model.Index{}
	document := func(path string, refs ...string) {
		doc := model.Document{Path: path}
		for _, ref := range refs {
			doc.Occurrences = append(doc.Occurrences, model.Occurrence{Symbol: ref, Roles: model.RoleReference})
		}
		idx.Documents = append(idx.Documents, doc)
	}
	document("cancel.go", "jobs/Quota#Release().")
	document("cancel_test.go", "jobs/Quota#", "jobs/Quota#Cancel().")
	document("notes/notes.go")
	document("quota.go", "jobs/Quota#")
	define := func(path string, line int, id, name, kind string) {
		decl := strings.Split(src[path], "\n")[line-1]
		idx.Symbols = append(idx.Symbols, model.Symbol{
			ID: id, DisplayName: name, Kind: kind, Signature: strings.TrimSuffix(decl, " {"),
			Definition: &model.Location{Path: path},
		})
	}
	define("cancel.go", 3, "jobs/Quota#", "Quota", "Type")
	define("cancel.go", 5, "jobs/Quota#Cancel().", "Cancel", "Method")
	define("cancel_test.go", 5, "jobs/TestCancellation().", "TestCancellation", "Function")
	define("notes/notes.go", 3, "notes/Release().", "Release", "Function")
	define("quota.go", 3, "jobs/Quota#Release().", "Release", "Method")
	return idx, nil
}

// Match adamap map --for <task> --tokens <budget>. The map emits paths and
// details, without line numbers, source bodies or an abstention decision.
func replay(idx *model.Index, req request) (result, string) {
	r := rank.Rank(idx, rank.Words(req.Task))
	files := rank.Fit(r.Files, req.Tokens)
	got := result{revision: sourceRevision, status: "listed"}
	for _, f := range files {
		for _, s := range f.Symbols {
			got.items = append(got.items, item{path: f.Path, id: s.ID, text: rank.Detail(s)})
		}
	}
	return got, rank.Text(files)
}
