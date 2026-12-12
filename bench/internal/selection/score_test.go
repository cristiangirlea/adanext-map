package selection

import (
	"strings"
	"testing"
)

func TestCoverage(t *testing.T) {
	src := snapshot(t)
	want := answers[6]
	target := want.required[0]
	body := strings.Join(strings.Split(src[target.path], "\n")[4:10], "\n")
	for _, tc := range []struct {
		name string
		item item
		want counts
	}{
		{"wrong file", item{"quota.go", target.id, 5, body}, counts{}},
		{"wrong symbol", item{target.path, "jobs/Quota#", 5, body}, counts{1, 0, 0}},
		{"signature only", item{target.path, target.id, 0, "(q Quota) Cancel(id string)"}, counts{1, 1, 0}},
		{"branch outside first excerpt", item{target.path, target.id, 5, strings.Join(strings.Split(body, "\n")[:4], "\n")}, counts{1, 1, 0}},
		{"different bytes", item{target.path, target.id, 5, strings.Replace(body, "return", "panic(0)", 1)}, counts{1, 1, 0}},
		{"wrong line", item{target.path, target.id, 4, body}, counts{1, 1, 0}},
		{"complete", item{target.path, target.id, 5, body}, counts{1, 1, 1}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := result{revision: revision(src), status: "complete", items: []item{tc.item, tc.item}}
			hits, pass := score(src, got, want)
			if hits != tc.want || pass != (tc.want.evidence == 1) {
				t.Fatalf("got %+v, pass %t", hits, pass)
			}
			got.revision = "another revision"
			if hits, pass := score(src, got, want); hits != (counts{}) || pass {
				t.Fatalf("wrong revision got credit: %+v, pass %t", hits, pass)
			}
		})
	}
}

func TestCancellationEvidence(t *testing.T) {
	src := snapshot(t)
	assertion := item{"cancel_test.go", "jobs/TestCancellation().", 8, strings.Join(strings.Split(src["cancel_test.go"], "\n")[7:10], "\n")}
	cancel := item{"cancel.go", "jobs/Quota#Cancel().", 5, strings.Join(strings.Split(src["cancel.go"], "\n")[4:10], "\n")}
	release := item{"quota.go", "jobs/Quota#Release().", 3, "(q Quota) Release(id string)"}
	got := result{revision: revision(src), status: "complete", items: []item{cancel, release}}
	if hits, pass := score(src, got, answers[0]); pass || hits != (counts{2, 2, 2}) {
		t.Fatal("gave full credit without the assertion")
	}
	got.items = append(got.items, assertion)
	if hits, pass := score(src, got, answers[0]); !pass || hits != (counts{3, 3, 3}) {
		t.Fatal("missed cancellation evidence with a related signature")
	}
	got.items[1].text = strings.Join(strings.Split(src["quota.go"], "\n")[2:5], "\n")
	if _, pass := score(src, got, answers[0]); !pass {
		t.Fatal("missed cancellation evidence with the related method")
	}
	got.items = append(got.items, item{"notes/notes.go", "notes/Release().", 3, "Release(version string) string"})
	if _, pass := score(src, got, answers[0]); pass {
		t.Fatal("accepted the unrelated helper")
	}
}

func TestOutcomes(t *testing.T) {
	src := snapshot(t)
	quota := item{"quota.go", "jobs/Quota#Release().", 3, "(q Quota) Release(id string)"}
	notes := item{"notes/notes.go", "notes/Release().", 3, "Release(version string) string"}
	for _, tc := range []struct {
		name           string
		caseIndex      int
		status, reason string
		items          []item
		pass           bool
	}{
		{"signature", 1, "listed", "", []item{quota}, true},
		{"duplicate with body", 1, "listed", "", []item{quota, {quota.path, quota.id, 3, "func " + quota.text + " {\n\tdelete(q, id)\n}"}}, false},
		{"clipped", 1, "listed", "", []item{{quota.path, quota.id, 3, "Release..."}}, false},
		{"body on interface query", 1, "listed", "", []item{{quota.path, quota.id, 3, quota.text + " {\n\tdelete(q, id)\n}"}}, false},
		{"both alternatives", 2, "ambiguous", "", []item{quota, notes}, true},
		{"one alternative", 2, "ambiguous", "", []item{quota}, false},
		{"duplicate alternative", 2, "ambiguous", "", []item{quota, quota}, false},
		{"unlabelled tie", 2, "listed", "", []item{quota, notes}, false},
		{"no worker", 3, "no match", "", nil, true},
		{"unrelated code", 3, "no match", "", []item{notes}, false},
		{"partial", 4, "partial", "body exceeds budget", []item{quota}, true},
		{"silent omission", 4, "partial", "", []item{quota}, false},
		{"no location", 4, "partial", "body exceeds budget", []item{{quota.path, quota.id, 0, quota.text}}, false},
		{"false stale claim", 5, "stale", "", nil, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := result{revision(src), tc.status, tc.reason, tc.items}
			if _, pass := score(src, got, answers[tc.caseIndex]); pass != tc.pass {
				t.Fatalf("got pass %t", pass)
			}
			got.revision = "another revision"
			if _, pass := score(src, got, answers[tc.caseIndex]); pass {
				t.Fatal("accepted wrong revision")
			}
		})
	}
}

func TestStale(t *testing.T) {
	live := snapshot(t)
	live["cancel.go"] = "\n" + live["cancel.go"]
	got := result{revision: sourceRevision, status: "stale"}
	if _, pass := score(live, got, answers[5]); !pass {
		t.Fatal("rejected abstention after an edit")
	}
	got.revision = revision(live)
	if _, pass := score(live, got, answers[5]); pass {
		t.Fatal("accepted a response from the wrong index")
	}
	got.revision = sourceRevision
	got.items = []item{{"quota.go", "jobs/Quota#Release().", 3, "(q Quota) Release(id string)"}}
	if hits, pass := score(live, got, answers[5]); pass || hits != (counts{}) {
		t.Fatal("accepted stale content")
	}
	// Even a byte-identical excerpt is stale when another file changes.
	got.status = "complete"
	if hits, pass := score(live, got, answers[1]); pass || hits != (counts{}) {
		t.Fatal("credited an unchanged signature from a stale snapshot")
	}
}
