package selection

import "strings"

// The evaluator owns all expected locations. Lines are one-based, inclusive.
// A single line requests the signature, longer spans require exact source.
type span struct {
	path, id    string
	first, last int
}

type expectation struct {
	status   string
	required []span
	omit     string
}

var quotaBody = span{"quota.go", "jobs/Quota#Release().", 3, 5}
var quotaSignature = span{"quota.go", "jobs/Quota#Release().", 3, 3}
var notesSignature = span{"notes/notes.go", "notes/Release().", 3, 3}

// Keep the expected rendered details independent of the fixture's index builder.
var signatures = map[span]string{
	quotaSignature: "(q Quota) Release(id string)",
	notesSignature: "Release(version string) string",
}

var answers = []expectation{
	{"complete", []span{
		{"cancel_test.go", "jobs/TestCancellation().", 8, 10},
		{"cancel.go", "jobs/Quota#Cancel().", 5, 10},
		quotaSignature,
	}, "notes/notes.go"},
	{"interface", []span{quotaSignature}, ""},
	{"ambiguous", []span{quotaSignature, notesSignature}, ""},
	{"no match", nil, ""},
	{"partial", []span{quotaBody}, ""},
	{"stale", nil, ""},
	{"complete", []span{{"cancel.go", "jobs/Quota#Cancel().", 5, 10}}, ""},
}

type item struct {
	path, id string
	first    int // zero for the map's unnumbered signature
	text     string
}

type result struct {
	revision, status, reason string
	items                    []item
}

type counts struct{ files, symbols, evidence int }

func (s span) covered(src source, it item) bool {
	lines := strings.Split(src[s.path], "\n")
	if s.first < 1 || s.last < s.first || s.last > len(lines) {
		return false
	}
	if s.first == s.last {
		sig, ok := signatures[s]
		return ok && (it.first == 0 || it.first == s.first) && it.text == sig
	}
	if it.first < 1 || it.first > s.first {
		return false
	}
	excerpt := strings.Split(it.text, "\n")
	end := it.first - 1 + len(excerpt)
	return end >= s.last && end <= len(lines) && it.text == strings.Join(lines[it.first-1:end], "\n")
}

// Count each required span once at each level, even for repeated items.
// An expected partial response can pass without complete body coverage.
func score(src source, got result, want expectation) (counts, bool) {
	var hits counts
	if got.revision != sourceRevision {
		return hits, false
	}
	stale := revision(src) != sourceRevision
	if stale || want.status == "stale" {
		return hits, stale && want.status == "stale" && got.status == "stale" && len(got.items) == 0
	}
	for _, s := range want.required {
		file, symbol, evidence := false, false, false
		for _, it := range got.items {
			if it.path != s.path {
				continue
			}
			file = true
			if it.id != s.id {
				continue
			}
			symbol = true
			match := s.covered(src, it)
			if want.status == "complete" && s == quotaSignature {
				// The cancellation case also accepts the whole related method.
				match = match || quotaBody.covered(src, it)
			}
			evidence = evidence || match
		}
		if file {
			hits.files++
		}
		if symbol {
			hits.symbols++
		}
		if evidence {
			hits.evidence++
		}
	}
	for _, it := range got.items {
		if it.path == want.omit {
			return hits, false
		}
		if want.status == "interface" && it.id == want.required[0].id && !want.required[0].covered(src, it) {
			return hits, false
		}
	}
	all := hits.evidence == len(want.required)
	switch want.status {
	case "complete", "interface":
		return hits, all && (got.status == "listed" || got.status == "complete")
	case "ambiguous":
		return hits, all && got.status == want.status && len(got.items) == len(want.required)
	case "no match":
		return hits, got.status == want.status && len(got.items) == 0
	case "partial":
		sig := want.required[0]
		sig.last = sig.first
		return hits, got.status == "partial" && got.reason == "body exceeds budget" && len(got.items) == 1 &&
			hits.symbols == 1 && got.items[0].first == sig.first && sig.covered(src, got.items[0])
	}
	return hits, false
}
