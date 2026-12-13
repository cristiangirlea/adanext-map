package pack_test

import (
	"crypto/sha256"
	"fmt"
	"maps"
	"math"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/cristiangirlea/adanext-map/internal/model"
	"github.com/cristiangirlea/adanext-map/internal/pack"
)

type files map[string]string

func TestQualifiedPackage(t *testing.T) {
	src := files{
		"one/calls.go": "package calls\nfunc Open() {}",
		"two/calls.go": "package testcalls\nfunc Open() {}",
	}
	a := symbol("one/calls.go", "scip-go gomod example.com/m v1 `example.com/m/one`/", "Open")
	b := symbol("two/calls.go", "scip-go gomod example.com/m v1 `example.com/m/two`/", "Open")
	got := run(src, "calls.Open", a, b)
	if got.Status != "complete" || got.Rendered != "one/calls.go:2\nfunc Open() {}" {
		t.Errorf("package qualifier: %+v", got)
	}
	if got := pack.Select(nil, revision(src), src, pack.Request{Task: "Open", Tokens: 100, Bytes: 400}); got.Status != "partial" || got.Rendered != "" || got.Reason != "index unavailable" {
		t.Errorf("missing index: %+v", got)
	}
	// The package name can differ from its import path's final segment.
	pkg := model.Symbol{ID: "scip-go gomod example.com/m v1 `example.com/m/one`/", Kind: "Package", DisplayName: "calls"}
	src["one/calls.go"] = ""
	if got := run(src, "calls.Open", pkg, a, b); got.Status != "partial" || got.Rendered != "" {
		t.Errorf("missing source for calls: %+v", got)
	}
	src["two/calls.go"] = "package calls\nfunc Open() {}"
	if got := run(src, "calls.Open", pkg, a, b); got.Status != "ambiguous" || got.Reason == "" || got.Rendered != "two/calls.go:2\nOpen()" {
		t.Errorf("false unique target: %+v", got)
	}
}

func TestDiagnosticReferences(t *testing.T) {
	src := files{
		"job.go":      "package p\nfunc Start() { Send() }\nfunc Other() { Ignore() }",
		"dep.go":      "package p\nfunc Send() { Start(); Ignore() }\nfunc Ignore() {}",
		"job_test.go": "package p\nfunc TestA(t *testing.T) { Start() }\nfunc TestB(t *testing.T) { Start() }",
	}
	start, send, ignore := symbol("job.go", "p/", "Start"), symbol("dep.go", "p/", "Send"), symbol("dep.go", "p/", "Ignore")
	ref := func(s model.Symbol) model.Occurrence {
		return model.Occurrence{Symbol: s.ID, Roles: model.RoleReference}
	}
	testRef := ref(start)
	testRef.Range = model.Range{StartLine: 2, StartCol: 27, EndLine: 2, EndCol: 32}
	idx := &model.Index{
		Symbols: []model.Symbol{start, send, ignore, symbol("job_test.go", "p/", "TestA"), symbol("job_test.go", "p/", "TestB")},
		Documents: []model.Document{
			{Path: "job.go", Occurrences: []model.Occurrence{ref(send), ref(ignore), ref(send)}},
			{Path: "dep.go", Occurrences: []model.Occurrence{ref(start), ref(ignore)}},
			{Path: "job_test.go", Occurrences: []model.Occurrence{testRef}},
		},
	}
	const target = "job.go:2\nfunc Start() { Send() }"
	const test = target + "\njob_test.go:3\nfunc TestB(t *testing.T) { Start() }"
	const full = test + "\ndep.go:2\nSend()"
	request := pack.Request{Task: "failing test for Start", Bytes: len(full), Tokens: 100}
	selectNow := func() pack.Result { return pack.Select(idx, revision(src), src, request) }
	if got := selectNow(); got.Status != "complete" || got.Rendered != full || len(got.Items) != 3 || got.Items[2].Body || !got.Items[1].Body {
		t.Fatalf("wrong test, duplicate, or unrelated reference: %+v", got)
	}
	for i, x := range selectNow().Items {
		path := []string{"job.go", "job_test.go", "dep.go"}[i]
		line := []int{2, 3, 2}[i]
		want := []string{"func Start() { Send() }", "func TestB(t *testing.T) { Start() }", "Send()"}[i]
		if x.Path != path || x.First != line || x.Last != line || x.SourceDigest != sha256.Sum256([]byte(src[path])) ||
			src[path][x.From:x.To] != want || full[x.Start:x.End] != want {
			t.Errorf("item %d: %+v", i, x)
		}
	}
	request.Bytes = len(test) - 1
	if got := selectNow(); got.Status != "partial" || got.Rendered != target || got.Reason != "test exceeds budget" {
		t.Errorf("clipped test: %+v", got)
	}
	request.Bytes = len(full)
	request.Task = "Start"
	if got := selectNow(); got.Rendered != target {
		t.Errorf("unexpected expansion: %+v", got)
	}
	request.Task = "failing test for Start"
	for _, r := range []model.Range{{}, {StartLine: 2, StartCol: 28, EndLine: 2, EndCol: 33}} {
		idx.Documents[2].Occurrences[0].Range = r
		if got := selectNow(); got.Status != "partial" || got.Rendered != target || got.Reason != "test unavailable" {
			t.Errorf("unverified test: %+v", got)
		}
	}
	idx.Documents[2].Occurrences[0].Range = model.Range{}
	src["job_test.go"] = "package p\nvar f=Start\nfunc TestA(t *testing.T) { Start:=1; println(0) }"
	if got := selectNow(); got.Status != "partial" || got.Rendered != target {
		t.Errorf("assigned a package-level reference to a test: %+v", got)
	}
}

func TestIncompleteAlternatives(t *testing.T) {
	src := files{"a.go": "package a\nfunc Get() {}", "b.go": "package b\nfunc Get() {}"}
	idx := &model.Index{
		Documents: []model.Document{{Path: "a.go"}, {Path: "b.go"}},
		Symbols:   []model.Symbol{symbol("a.go", "a/", "Get"), symbol("b.go", "b/", "Get")},
	}
	r := pack.Select(idx, revision(src), src, pack.Request{Task: "Get", Bytes: len("a.go:2\nGet()"), Tokens: 100})
	if r.Status != "ambiguous" || r.Reason == "" || r.Rendered != "a.go:2\nGet()" {
		t.Errorf("hid ambiguity: %+v", r)
	}
	idx.Symbols[1].Definition.Path = "a.go"
	if got := pack.Select(idx, revision(src), src, pack.Request{Task: "Get", Bytes: 100, Tokens: 100}); got.Rendered != "" || len(got.Items) != 0 {
		t.Errorf("credited one declaration under two identities: %+v", got)
	}
}

func revision(src files) string {
	h := sha256.New()
	for _, p := range slices.Sorted(maps.Keys(src)) {
		fmt.Fprintf(h, "%s%c%s%c", p, 0, src[p], 0)
	}
	return fmt.Sprintf("%x", h.Sum(nil))
}

func symbol(p, prefix, name string) model.Symbol {
	kind := "Function"
	if strings.HasSuffix(prefix, "#") {
		kind = "Method"
	}
	return model.Symbol{ID: prefix + name + "().", Kind: kind, DisplayName: name, Definition: &model.Location{Path: p}}
}

func run(src files, task string, syms ...model.Symbol) pack.Result {
	idx := &model.Index{Symbols: syms}
	for _, p := range slices.Sorted(maps.Keys(src)) {
		idx.Documents = append(idx.Documents, model.Document{Path: p})
	}
	return pack.Select(idx, revision(src), src, pack.Request{Task: task, Bytes: 1000, Tokens: 250})
}

func TestReceiverAndAmbiguity(t *testing.T) {
	src := files{"log.go": "package log\ntype A[T any] struct{}\nfunc (a *A[T]) Flush() { println(1) }\nfunc (b B) Flush() { println(2) }\nfunc Flush() {}\n", "sys/log.go": "package sys\nfunc Flush() {}\n"}
	a, b := symbol("log.go", "log/A#", "Flush"), symbol("log.go", "log/B#", "Flush")
	f, g := symbol("log.go", "log/", "Flush"), symbol("sys/log.go", "sys/", "Flush")
	got := run(src, "Explain Flush", a, b, f, g)
	if got.Status != "ambiguous" || len(got.Items) != 4 || strings.Contains(got.Rendered, "{") || !reflect.DeepEqual(got, run(src, "Explain Flush", g, f, b, a)) {
		t.Fatalf("unqualified: %+v", got)
	}
	for q, expected := range map[string]string{"A.Flush": "log.go:3\nfunc (a *A[T]) Flush() { println(1) }", "What does B.Flush do?": "log.go:4\nfunc (b B) Flush() { println(2) }", "sys.Flush": "sys/log.go:2\nfunc Flush() {}"} {
		got := run(src, q, a, b, f, g)
		if got.Status != "complete" || got.Rendered != expected {
			t.Errorf("%q: %+v", q, got)
		}
	}
	for _, q := range []string{"", "Flushable", "Other.Flush", "How do we do that?"} {
		if got := run(src, q, a, b, f, g); got.Status != "no match" || got.Rendered != "" {
			t.Errorf("%q: %+v", q, got)
		}
	}
}

func TestExactBytes(t *testing.T) {
	const body = "func Écrire(\r\n\ts string,\r\n) {\r\n\tprintln(\"你好\", s)\r\n}"
	const sig = "Écrire(\r\n\ts string,\r\n)"
	const path = "é.go"
	src := files{path: "package p\r\n//line other.go:42\r\n/*é*/ " + body + "\r\nfunc Other() {}\r\n"}
	s := symbol(path, "p/", "Écrire")
	s.ID = "scip-go gomod example.com/m v1 `example.com/m/p`/`Écrire`()."
	const expected = "68b7067034b880de56baf428ae28ecc7030719e49736d7884e41141bf6584927"
	if revision(src) != expected {
		t.Fatal("unexpected Unicode fixture digest")
	}
	s.Definition.Range = model.Range{StartLine: 2, StartCol: 12, EndLine: 2, EndCol: 19}
	idx := &model.Index{Documents: []model.Document{{Path: path}}, Symbols: []model.Symbol{s}}
	label := path + ":3\n"
	full, short := label+body, label+sig
	for _, tc := range []struct {
		bytes, tokens int
		text, status  string
	}{
		{len(full), (len(full) + 3) / 4, full, "complete"},
		{len(full) - 1, 100, short, "partial"},
		{math.MaxInt, (len(full)+3)/4 - 1, short, "partial"},
		{len(short), math.MaxInt, short, "partial"},
		{100, 8, short, "partial"},
		{100, 7, "", "budget exhausted"},
		{len(short) - 1, 100, "", "budget exhausted"},
		{0, 20, "", "budget exhausted"},
		{100, -1, "", "budget exhausted"},
	} {
		got := pack.Select(idx, revision(src), src, pack.Request{Task: "Écrire", Bytes: tc.bytes, Tokens: tc.tokens})
		if got.Status != tc.status || got.Rendered != tc.text || got.Digest != sha256.Sum256([]byte(tc.text)) || got.Revision != revision(src) {
			t.Fatalf("%+v: %+v", tc, got)
		}
		if tc.text == "" {
			if len(got.Items) != 0 {
				t.Fatal("empty result has items")
			}
			continue
		}
		x := got.Items[0]
		if x.First != 3 || x.Last != 3+strings.Count(tc.text, "\n")-1 || x.SourceDigest != sha256.Sum256([]byte(src[path])) || x.ID != s.ID || x.Path != path || x.Start != len(label) || x.End != len(tc.text) || src[path][x.From:x.To] != tc.text[len(label):] {
			t.Errorf("wrong provenance: %+v", x)
		}
	}
	s.Definition.Range.StartCol--
	if got := run(src, "Écrire", s); got.Status != "partial" || got.Rendered != "" {
		t.Errorf("accepted wrong column: %+v", got)
	}
}

func TestMissingEvidence(t *testing.T) {
	s := symbol("a.go", "p/A#", "Move")
	s.Signature = "func (a A) Move()"
	for _, input := range []string{
		"", "package p\nfunc (b B) Move() {}", "package p\nfunc Move() {}",
		"package p\nfunc (a A) Move() {", "package p\nfunc (a A) Move() {}\nfunc (a A) Move() {}",
	} {
		got := run(files{"a.go": input}, "Move", s)
		if got.Status != "partial" || got.Rendered != "" || got.Reason == "" {
			t.Errorf("unverified: %+v", got)
		}
	}
	src := files{"a.go": "package p\nfunc (a A) Move()\n"}
	if got := run(src, "Move", s); got.Status != "partial" || got.Rendered != "a.go:2\n(a A) Move()" || got.Reason != "body unavailable" {
		t.Errorf("no body: %+v", got)
	}
	src["a.go"] += "func (a A) Next() {}"
	if got := run(src, "failing test for Next", symbol("a.go", "p/A#", "Next")); got.Status != "partial" || got.Reason != "test unavailable" {
		t.Errorf("no test: %+v", got)
	}
}

func TestStaleAndUnsafeInput(t *testing.T) {
	src := files{"a.go": "package p\nfunc Open() {}", "b.go": "package p"}
	idx := &model.Index{Documents: []model.Document{{Path: "a.go"}}, Symbols: []model.Symbol{symbol("a.go", "p/", "Open")}}
	rev := revision(src)
	src["b.go"] += "\n"
	req := pack.Request{Task: "Open", Tokens: 100, Bytes: 400}
	if got := pack.Select(idx, rev, src, req); got.Status != "stale" || len(got.Items) > 0 || got.Rendered != "" {
		t.Errorf("edit elsewhere: %+v", got)
	}
	for _, bad := range []string{"../a.go", "a\n.go", "a\\b.go", "./a.go", "a\x00.go", "a\xff.go"} {
		if got := run(files{bad: src["a.go"]}, "Open", symbol(bad, "p/", "Open")); got.Status != "stale" || got.Rendered != "" || len(got.Items) != 0 {
			t.Errorf("unsafe path: %q", bad)
		}
	}
	for _, bad := range []string{"\xff", "\x00"} {
		if got := run(files{"a.go": src["a.go"] + bad}, "Open", idx.Symbols...); got.Status != "stale" || got.Rendered != "" || len(got.Items) != 0 {
			t.Errorf("invalid bytes: %q", bad)
		}
	}
}

func TestEscapedMethod(t *testing.T) {
	const decl = "func (f *FichierÉté) Écrire() {}"
	src := files{"x.go": "package p\n" + decl}
	s := symbol("x.go", "p/FichierÉté#", "Écrire")
	s.ID = "scip-go gomod example.com/m v1 `example.com/m/p`/`FichierÉté`#`Écrire`()."
	got := run(src, "p.FichierÉté.Écrire", s)
	if got.Status != "complete" || got.Rendered != "x.go:2\n"+decl || len(got.Items) != 1 || got.Items[0].ID != s.ID {
		t.Errorf("escaped method: %+v", got)
	}
	missing := symbol("x.go", "p/", "Open")
	for _, in := range []string{"", "package p\nfunc Open() {"} {
		if got := run(files{"x.go": in}, "p.Open", missing); got.Status != "partial" || got.Rendered != "" {
			t.Errorf("unavailable package: %+v", got)
		}
	}
}

func TestRepeatedDefinition(t *testing.T) {
	src := files{"a.go": "package p\nfunc init() {}"}
	s := symbol("a.go", "p/", "init")
	s.Definition.Range = model.Range{StartLine: 1, StartCol: 5, EndLine: 1, EndCol: 9}
	occ := model.Occurrence{Symbol: s.ID, Roles: model.RoleDefinition, Range: s.Definition.Range}
	idx := &model.Index{Symbols: []model.Symbol{s}, Documents: []model.Document{{Path: "a.go", Occurrences: []model.Occurrence{occ, occ}}}}
	req := pack.Request{Task: "init", Tokens: 100, Bytes: 400}
	if got := pack.Select(idx, revision(src), src, req); got.Status != "complete" || got.Rendered != "a.go:2\nfunc init() {}" {
		t.Errorf("duplicate occurrence: %+v", got)
	}
	src["b.go"] = "package p\nfunc init() { println(2) }"
	idx.Documents = append(idx.Documents, model.Document{Path: "b.go", Occurrences: []model.Occurrence{occ}})
	if got := pack.Select(idx, revision(src), src, req); got.Status != "partial" || got.Rendered != "" || got.Reason == "" {
		t.Errorf("conflicting definitions: %+v", got)
	}
}

func TestReferencingTestDiscovery(t *testing.T) {
	start := symbol("a.go", "p/", "Start")
	ref := model.Occurrence{Symbol: start.ID, Roles: model.RoleReference}
	for _, tc := range []struct{ name, prefix, decl string }{
		{"TestingHelper", "p/", "func TestingHelper(t *testing.T) { Start() }"},
		{"TestMethod", "p/A#", "func (a A) TestMethod(t *testing.T) { Start() }"},
		{"TestMain", "p/", "func TestMain(m *testing.M) { Start() }"},
		{"TestHelper", "p/", "func TestHelper() { Start() }"},
		{"TestReturn", "p/", "func TestReturn(t *testing.T) int { Start(); return 0 }"},
	} {
		src := files{"a.go": "package p\nfunc Start() {}", "helper_test.go": "package p\n" + tc.decl}
		idx := &model.Index{Symbols: []model.Symbol{start, symbol("helper_test.go", tc.prefix, tc.name)}, Documents: []model.Document{{Path: "a.go"}, {Path: "helper_test.go", Occurrences: []model.Occurrence{ref}}}}
		req := pack.Request{Task: "failing test for Start", Tokens: 100, Bytes: 400}
		if got := pack.Select(idx, revision(src), src, req); got.Status != "partial" || got.Reason != "test unavailable" {
			t.Errorf("false test %s: %s", tc.name, got.Rendered)
		}
		src["a_test.go"] = "package p\nfunc TestStart(t *testing.T) { Start() }"
		idx.Documents = append(idx.Documents, model.Document{Path: "a_test.go", Occurrences: []model.Occurrence{ref}})
		idx.Symbols = append(idx.Symbols, symbol("a_test.go", "p/", "TestStart"))
		if got := pack.Select(idx, revision(src), src, req); got.Status != "complete" || len(got.Items) != 2 || got.Items[1].Path != "a_test.go" {
			t.Errorf("missed real test alongside %s: %s", tc.name, got.Rendered)
		}
	}
}

func BenchmarkReferencingTests(b *testing.B) {
	for _, n := range []int{100, 500, 1000} {
		b.Run(fmt.Sprint(n), func(b *testing.B) {
			start := symbol("a.go", "p/", "Start")
			idx := &model.Index{Symbols: []model.Symbol{start}, Documents: []model.Document{{Path: "a.go"}, {Path: "a_test.go"}}}
			var data strings.Builder
			data.WriteString("package p\n")
			for i := 1; i <= n; i++ {
				name := fmt.Sprintf("Test%d", i)
				head := "func " + name + "(t *testing.T) { "
				data.WriteString(head + "Start() }\n")
				idx.Symbols = append(idx.Symbols, symbol("a_test.go", "p/", name))
				ref := model.Occurrence{Symbol: start.ID, Roles: model.RoleReference, Range: model.Range{StartLine: i, StartCol: len(head), EndLine: i, EndCol: len(head) + 5}}
				idx.Documents[1].Occurrences = append(idx.Documents[1].Occurrences, ref, ref)
			}
			src := files{"a.go": "package p\nfunc Start() {}", "a_test.go": data.String()}
			rev := revision(src)
			for b.Loop() {
				got := pack.Select(idx, rev, src, pack.Request{Task: "failing test for Start", Tokens: 20, Bytes: 80})
				if got.Status != "partial" || got.Reason != "test unavailable" {
					b.Fatal("picked a test from many")
				}
			}
		})
	}
}
