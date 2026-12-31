package scip

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	scippb "github.com/scip-code/scip/bindings/go/scip"
	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/proto"

	"github.com/cristiangirlea/adanext-map/internal/model"
	"github.com/cristiangirlea/adanext-map/internal/scip/sciptest"
)

func rng(sl, sc, el, ec int) model.Range {
	return model.Range{StartLine: sl, StartCol: sc, EndLine: el, EndCol: ec}
}

func at(path string, r model.Range) *model.Location { return &model.Location{Path: path, Range: r} }

func wantFixture() *model.Index {
	enclosing := rng(2, 0, 5, 1)
	return &model.Index{
		Tool:        model.Tool{Name: "scip-go", Version: "v0.2.7"},
		ProjectRoot: "file:///work/m",
		Documents: []model.Document{
			{
				Path:     "pkg/a.go",
				Language: "go",
				Locals: []model.Symbol{
					{ID: "local 0", DisplayName: "sum", Kind: "Variable", Definition: at("pkg/a.go", rng(3, 1, 3, 4))},
				},
				Occurrences: []model.Occurrence{
					{Range: rng(2, 5, 2, 8), Symbol: sciptest.Add, Roles: model.RoleDefinition, Enclosing: &enclosing},
					{Range: rng(3, 1, 3, 4), Symbol: "local 0", Roles: model.RoleDefinition | model.RoleWrite},
					{Range: rng(4, 8, 4, 11), Symbol: "local 0", Roles: model.RoleReference | model.RoleRead},
					{Range: rng(7, 5, 7, 10), Symbol: sciptest.Adder, Roles: model.RoleDefinition},
				},
			},
			{
				Path:     "pkg/b.go",
				Language: "go",
				Locals: []model.Symbol{
					{ID: "local 0", DisplayName: "x", Definition: at("pkg/b.go", rng(8, 1, 8, 2))},
				},
				Occurrences: []model.Occurrence{
					{Range: rng(2, 7, 2, 12), Symbol: sciptest.Fmt, Roles: model.RoleReference | model.RoleImport},
					{Range: rng(4, 5, 4, 9), Symbol: sciptest.Impl, Roles: model.RoleDefinition},
					{Range: rng(6, 9, 7, 2), Symbol: sciptest.Add, Roles: model.RoleReference},
					{Range: rng(8, 1, 8, 2), Symbol: "local 0", Roles: model.RoleDefinition},
					{Range: rng(9, 1, 9, 4), Symbol: sciptest.AdderAdd, Roles: model.RoleDefinition},
				},
			},
		},
		Symbols: []model.Symbol{
			{
				ID: sciptest.Add, DisplayName: "Add", Kind: "Function",
				Doc: "Add returns the sum.", Signature: "func Add(a, b int) int",
				Definition: at("pkg/a.go", rng(2, 5, 2, 8)),
			},
			{ID: sciptest.Adder, DisplayName: "Adder", Kind: "Interface", Definition: at("pkg/a.go", rng(7, 5, 7, 10))},
			{ID: sciptest.AdderAdd, Definition: at("pkg/b.go", rng(9, 1, 9, 4))},
			{
				ID: sciptest.Impl, DisplayName: "impl", Kind: "Struct", Definition: at("pkg/b.go", rng(4, 5, 4, 9)),
				Relationships: []model.Relationship{{Symbol: sciptest.Adder, Implementation: true}},
			},
			{ID: sciptest.Fmt, DisplayName: "fmt", Kind: "Package"},
		},
	}
}

// diff renders both sides as JSON, which names the field that differs.
func diff(t *testing.T, got, want *model.Index) {
	t.Helper()
	if reflect.DeepEqual(got, want) {
		return
	}
	g, _ := json.MarshalIndent(got, "", "  ")
	w, _ := json.MarshalIndent(want, "", "  ")
	t.Fatalf("model differs\ngot:\n%s\nwant:\n%s", g, w)
}

func TestConvertBuildsTheModel(t *testing.T) {
	got, _, err := Convert(sciptest.Index())
	if err != nil {
		t.Fatal(err)
	}
	diff(t, got, wantFixture())
}

func TestDecodeReadsTheSerializedIndex(t *testing.T) {
	got, _, err := Decode(sciptest.Bytes(t, sciptest.Index()))
	if err != nil {
		t.Fatal(err)
	}
	diff(t, got, wantFixture())
}

func TestDecodeRefusesBytesThatAreNotAnIndex(t *testing.T) {
	_, _, err := Decode([]byte{0xff, 0xff, 0xff})
	if err == nil || !strings.Contains(err.Error(), "not a SCIP index") {
		t.Fatalf("err = %v, want one saying it is not a SCIP index", err)
	}
}

func TestConvertMergesADocumentListedTwice(t *testing.T) {
	x := sciptest.Index()
	again := &scippb.Document{
		RelativePath: "pkg/a.go",
		Occurrences:  []*scippb.Occurrence{{Range: []int32{9, 0, 3}, Symbol: sciptest.Impl}},
	}
	x.Documents = append(x.Documents, again)
	got, _, err := Convert(x)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Documents) != 2 {
		t.Fatalf("%d documents, want the two paths once each", len(got.Documents))
	}
	occs := got.Documents[0].Occurrences
	if last := occs[len(occs)-1]; last.Symbol != sciptest.Impl || last.Range != rng(9, 0, 9, 3) {
		t.Fatalf("a.go's last occurrence is %+v, want the merged reference to impl", last)
	}
}

func TestConvertReadsTypedRangesBeforePackedOnes(t *testing.T) {
	x := sciptest.Index()
	x.Documents[1].Occurrences = []*scippb.Occurrence{
		{
			Symbol:              sciptest.Impl,
			TypedRange:          &scippb.Occurrence_SingleLineRange{SingleLineRange: &scippb.SingleLineRange{Line: 9, StartCharacter: 2, EndCharacter: 5}},
			TypedEnclosingRange: &scippb.Occurrence_SingleLineEnclosingRange{SingleLineEnclosingRange: &scippb.SingleLineRange{Line: 9, StartCharacter: 0, EndCharacter: 7}},
		},
		{
			Symbol: sciptest.Adder,
			// Both encodings set: the typed one wins, as SCIP says.
			Range:          []int32{1, 1, 2},
			TypedRange:     &scippb.Occurrence_SingleLineRange{SingleLineRange: &scippb.SingleLineRange{Line: 11, StartCharacter: 3, EndCharacter: 6}},
			EnclosingRange: []int32{1, 0, 3},
			TypedEnclosingRange: &scippb.Occurrence_MultiLineEnclosingRange{MultiLineEnclosingRange: &scippb.MultiLineRange{
				StartLine: 10, StartCharacter: 1, EndLine: 12, EndCharacter: 4,
			}},
		},
	}
	got, _, err := Convert(x)
	if err != nil {
		t.Fatal(err)
	}
	enc1, enc2 := rng(9, 0, 9, 7), rng(10, 1, 12, 4)
	want := []model.Occurrence{
		{Range: rng(9, 2, 9, 5), Symbol: sciptest.Impl, Roles: model.RoleReference, Enclosing: &enc1},
		{Range: rng(11, 3, 11, 6), Symbol: sciptest.Adder, Roles: model.RoleReference, Enclosing: &enc2},
	}
	if occs := got.Documents[1].Occurrences; !reflect.DeepEqual(occs, want) {
		t.Fatalf("occurrences = %+v, want %+v", occs, want)
	}
}

func TestConvertCombinesSymbolDescriptions(t *testing.T) {
	x := sciptest.Index()
	// impl described again after its first description: the first non-empty value of each field
	// wins, and the relationships combine; one with no kind set is dropped.
	x.Documents[1].Symbols = append(x.Documents[1].Symbols, &scippb.SymbolInformation{
		Symbol:        sciptest.Impl,
		DisplayName:   "other",
		Kind:          scippb.SymbolInformation_Class,
		Documentation: []string{"impl adds."},
		Relationships: []*scippb.Relationship{
			{Symbol: sciptest.Adder, IsReference: true},
			{Symbol: sciptest.Fmt, IsTypeDefinition: true},
			{Symbol: sciptest.Add},
		},
	})
	// An external local symbol has no document to belong to and is dropped.
	x.ExternalSymbols = append(x.ExternalSymbols, &scippb.SymbolInformation{Symbol: "local 5"})
	got, _, err := Convert(x)
	if err != nil {
		t.Fatal(err)
	}
	var impl model.Symbol
	for _, s := range got.Symbols {
		if s.ID == "local 5" {
			t.Errorf("the external local symbol was kept")
		}
		if s.ID == sciptest.Impl {
			impl = s
		}
	}
	want := model.Symbol{
		ID: sciptest.Impl, DisplayName: "impl", Kind: "Struct", Doc: "impl adds.",
		Definition: at("pkg/b.go", rng(4, 5, 4, 9)),
		Relationships: []model.Relationship{
			{Symbol: sciptest.Adder, Implementation: true, Reference: true},
			{Symbol: sciptest.Fmt, TypeDefinition: true},
		},
	}
	if !reflect.DeepEqual(impl, want) {
		t.Fatalf("impl = %+v, want %+v", impl, want)
	}
}

func TestConvertRoles(t *testing.T) {
	x := sciptest.Index()
	x.Documents[1].Occurrences = []*scippb.Occurrence{
		// A second definition of Add: the first one, in a.go, stays its definition.
		{Range: []int32{1, 0, 3}, Symbol: sciptest.Add, SymbolRoles: int32(scippb.SymbolRole_Definition)},
		// A forward definition is a declaration, not the definition.
		{Range: []int32{2, 0, 3}, Symbol: sciptest.Impl, SymbolRoles: int32(scippb.SymbolRole_ForwardDefinition)},
	}
	got, _, err := Convert(x)
	if err != nil {
		t.Fatal(err)
	}
	if def := got.Symbols[0].Definition; def == nil || def.Path != "pkg/a.go" {
		t.Errorf("Add's definition = %+v, want the first, in pkg/a.go", def)
	}
	if roles := got.Documents[1].Occurrences[1].Roles; roles != model.RoleReference {
		t.Errorf("the forward definition's roles = %b, want reference only", roles)
	}
	if got.Symbols[3].Definition != nil {
		t.Errorf("impl has a definition from a forward definition: %+v", got.Symbols[3].Definition)
	}
}

func TestConvertRejectsMalformedInput(t *testing.T) {
	cases := []struct {
		name   string
		break_ func(x *scippb.Index)
		want   string
	}{
		{"range of two ints", func(x *scippb.Index) { x.Documents[0].Occurrences[0].Range = []int32{1, 2} }, "3 or 4"},
		{"range of five ints", func(x *scippb.Index) { x.Documents[0].Occurrences[0].Range = []int32{1, 2, 3, 4, 5} }, "3 or 4"},
		{"no range", func(x *scippb.Index) { x.Documents[0].Occurrences[0].Range = nil }, "3 or 4"},
		{"negative range", func(x *scippb.Index) { x.Documents[0].Occurrences[0].Range = []int32{-1, 0, 3} }, "negative"},
		{"inverted range on a line", func(x *scippb.Index) { x.Documents[0].Occurrences[0].Range = []int32{5, 4, 2} }, "ends before"},
		{"inverted range over lines", func(x *scippb.Index) { x.Documents[0].Occurrences[0].Range = []int32{5, 0, 4, 9} }, "ends before"},
		{"inverted typed range", func(x *scippb.Index) {
			x.Documents[1].Occurrences[2].TypedRange = &scippb.Occurrence_MultiLineRange{MultiLineRange: &scippb.MultiLineRange{
				StartLine: 7, EndLine: 6,
			}}
		}, "ends before"},
		{"malformed enclosing range", func(x *scippb.Index) { x.Documents[0].Occurrences[1].EnclosingRange = []int32{1} }, "enclosing"},
		{"inverted typed enclosing range", func(x *scippb.Index) {
			x.Documents[0].Occurrences[1].TypedEnclosingRange = &scippb.Occurrence_SingleLineEnclosingRange{
				SingleLineEnclosingRange: &scippb.SingleLineRange{Line: 2, StartCharacter: 5, EndCharacter: 1},
			}
		}, "enclosing"},
		{"symbol information without a symbol", func(x *scippb.Index) { x.Documents[0].Symbols[0].Symbol = "" }, "no symbol"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			x := sciptest.Index()
			c.break_(x)
			got, _, err := Convert(x)
			if err == nil {
				t.Fatalf("no error; model %+v", got)
			}
			if !strings.Contains(err.Error(), c.want) {
				t.Fatalf("err = %q, want it to mention %q", err, c.want)
			}
		})
	}
}

// A symbol with many relationships costs time in proportion to their number: with a search per
// relationship, 200,000 of them took minutes.
func TestConvertTakesLinearTimeInRelationships(t *testing.T) {
	x := sciptest.Index()
	si := x.Documents[1].Symbols[0]
	for i := range 200_000 {
		si.Relationships = append(si.Relationships, &scippb.Relationship{Symbol: fmt.Sprint("s", i), IsReference: true})
	}
	start := time.Now()
	got, _, err := Convert(x)
	if err != nil {
		t.Fatal(err)
	}
	if took := time.Since(start); took > 10*time.Second {
		t.Fatalf("Convert took %s", took)
	}
	if n := len(got.Symbols[3].Relationships); n != 200_001 {
		t.Fatalf("impl has %d relationships, want 200001", n)
	}
}

func TestReadFileBoundsTheSize(t *testing.T) {
	data := sciptest.Bytes(t, sciptest.Index())
	path := filepath.Join(t.TempDir(), "index.scip")
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
	got, _, err := ReadFile(path, int64(len(data)))
	if err != nil {
		t.Fatalf("at exactly the limit: %v", err)
	}
	diff(t, got, wantFixture())

	_, _, err = ReadFile(path, int64(len(data))-1)
	if err == nil || !strings.Contains(err.Error(), "--max-bytes") {
		t.Fatalf("one byte over the limit: err = %v, want one naming --max-bytes", err)
	}
}

func TestReadFileRefusesANonPositiveLimit(t *testing.T) {
	if _, _, err := ReadFile("index.scip", 0); err == nil {
		t.Fatal("a limit of 0 was accepted")
	}
}

// SCIP specifies `/`, but indexers on Windows write `\`; either way the model gets the slash form.
func TestConvertNormalisesDocumentPaths(t *testing.T) {
	x := sciptest.Index()
	x.Documents[0].RelativePath = `pkg\a.go`
	x.Documents[1].RelativePath = `pkg\.\sub//b.go`
	got, _, err := Convert(x)
	if err != nil {
		t.Fatal(err)
	}
	var paths []string
	for _, d := range got.Documents {
		paths = append(paths, d.Path)
	}
	if want := []string{"pkg/a.go", "pkg/sub/b.go"}; !slices.Equal(paths, want) {
		t.Fatalf("paths %q, want %q", paths, want)
	}
	for _, s := range got.Symbols {
		if s.Definition != nil && strings.Contains(s.Definition.Path, `\`) {
			t.Errorf("%s defined at %q", s.ID, s.Definition.Path)
		}
	}
}

func TestConvertCleansSlashPaths(t *testing.T) {
	for in, want := range map[string]string{"a/./b.go": "a/b.go", "a//b.go": "a/b.go", "a/x/../b.go": "a/b.go"} {
		x := sciptest.Index()
		x.Documents = x.Documents[:1]
		x.Documents[0].RelativePath = in
		got, _, err := Convert(x)
		if err != nil {
			t.Fatalf("%q: %v", in, err)
		}
		if p := got.Documents[0].Path; p != want {
			t.Errorf("%q became %q, want %q", in, p, want)
		}
	}
}

// scip-go on Windows also indexes the test main Go generates in its build cache, a document whose
// path leaves the project; it is skipped, with its occurrences and symbols, and the rest converts.
func TestConvertSkipsADocumentOutsideTheProject(t *testing.T) {
	const outside = `..\..\go-build\d7\d74c8dab-d`
	x := sciptest.Index()
	x.Documents = append(x.Documents, &scippb.Document{
		RelativePath: outside,
		Language:     "go",
		Symbols:      []*scippb.SymbolInformation{{Symbol: "scip-go gomod example.com/m v1 `example.com/m/pkg`/testmain.", DisplayName: "testmain"}, {Symbol: "local 0"}},
		Occurrences: []*scippb.Occurrence{{
			Range: []int32{1, 0, 8}, Symbol: "scip-go gomod example.com/m v1 `example.com/m/pkg`/testmain.",
			SymbolRoles: int32(scippb.SymbolRole_Definition),
		}},
	})
	got, skipped, err := Convert(x)
	if err != nil {
		t.Fatal(err)
	}
	if skipped.Count != 1 || !slices.Equal(skipped.Paths, []string{strconv.Quote(outside)}) {
		t.Fatalf("skipped %+v, want the one document, quoted", skipped)
	}
	diff(t, got, wantFixture())
}

func TestConvertSkipsEveryKindOfPathOutsideTheProject(t *testing.T) {
	paths := []string{"/etc/passwd", `\x.go`, `C:\Windows\x.go`, `\server\share\x.go`,
		`\\server\share\x.go`, `\..`, `a\..\..\b`, "../x.go", "pkg/../../x.go", `pkg\..\..\x.go`,
		// Paths that clean to the project root itself name no file.
		"pkg/..", ".", `pkg\..`}
	x := sciptest.Index()
	for _, p := range paths {
		x.Documents = append(x.Documents, &scippb.Document{RelativePath: p})
	}
	got, skipped, err := Convert(x)
	if err != nil {
		t.Fatal(err)
	}
	if skipped.Count != len(paths) {
		t.Errorf("skipped %d, want %d", skipped.Count, len(paths))
	}
	if len(skipped.Paths) != maxSkippedPaths || skipped.Paths[0] != strconv.Quote(paths[0]) {
		t.Errorf("skipped paths %q, want the first %d, quoted", skipped.Paths, maxSkippedPaths)
	}
	diff(t, got, wantFixture())
}

// With Go's build cache on another drive than the project no relative path exists, and scip-go
// writes the test main it indexes there with no path; it is skipped like a path that leaves the project.
func TestConvertSkipsADocumentWithoutAPath(t *testing.T) {
	const symbol = "scip-go gomod example.com/m v1 `example.com/m/pkg.test`/main()."
	x := sciptest.Index()
	for range 2 {
		x.Documents = append(x.Documents, &scippb.Document{
			Language:    "go",
			Symbols:     []*scippb.SymbolInformation{{Symbol: symbol, DisplayName: "main"}, {Symbol: "local 0"}},
			Occurrences: []*scippb.Occurrence{{Range: []int32{1, 0, 4}, Symbol: symbol, SymbolRoles: int32(scippb.SymbolRole_Definition)}},
		})
	}
	x.Documents = append(x.Documents, &scippb.Document{RelativePath: "../x.go"})
	want := Skipped{Count: 3, Paths: []string{`""`, `""`, `"../x.go"`}}
	got, skipped, err := Convert(x)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(skipped, want) {
		t.Fatalf("skipped %+v, want %+v", skipped, want)
	}
	diff(t, got, wantFixture())
	decoded, skipped, err := Decode(sciptest.Bytes(t, x))
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(skipped, want) {
		t.Fatalf("Decode skipped %+v, want %+v", skipped, want)
	}
	diff(t, decoded, wantFixture())
}

func TestDecodeRefusesMoreItemsThanTheCountLimitsBeforeConverting(t *testing.T) {
	rel := func(n int) []*scippb.Relationship {
		var out []*scippb.Relationship
		for i := range n {
			out = append(out, &scippb.Relationship{Symbol: "r" + strconv.Itoa(i), IsReference: true})
		}
		return out
	}
	occs := func(n int, symbol string) []*scippb.Occurrence {
		var out []*scippb.Occurrence
		for range n {
			out = append(out, &scippb.Occurrence{Range: []int32{0, 0, 1}, Symbol: symbol})
		}
		return out
	}
	lim := model.Limits{Documents: 2, Symbols: 2, Occurrences: 2, Relationships: 2}
	for _, tc := range []struct {
		name string
		x    *scippb.Index
		want string
	}{
		{"documents", &scippb.Index{Documents: []*scippb.Document{
			{RelativePath: "a.go"}, {RelativePath: "b.go"}, {RelativePath: "c.go"}}}, "2 documents"},
		{"occurrences", &scippb.Index{Documents: []*scippb.Document{
			{RelativePath: "a.go", Occurrences: occs(3, "s")}}}, "2 occurrences"},
		{"occurrences without a symbol count too", &scippb.Index{Documents: []*scippb.Document{
			{RelativePath: "a.go", Occurrences: occs(3, "")}}}, "2 occurrences"},
		{"symbols in documents and external", &scippb.Index{
			Documents: []*scippb.Document{{RelativePath: "a.go", Symbols: []*scippb.SymbolInformation{
				{Symbol: "s0"}, {Symbol: "local 1"}}}},
			ExternalSymbols: []*scippb.SymbolInformation{{Symbol: "e"}}}, "2 symbols"},
		{"relationships over all symbols", &scippb.Index{
			Documents: []*scippb.Document{{RelativePath: "a.go", Symbols: []*scippb.SymbolInformation{
				{Symbol: "s0", Relationships: rel(2)}}}},
			ExternalSymbols: []*scippb.SymbolInformation{{Symbol: "e", Relationships: rel(1)}}}, "2 relationships"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, _, err := decode(sciptest.Bytes(t, tc.x), lim)
			if err == nil || !strings.Contains(err.Error(), "more than the limit of "+tc.want) {
				t.Fatalf("decode err = %v, want one naming the limit of %s", err, tc.want)
			}
		})
	}
	// At the limits, nothing is refused.
	ok := &scippb.Index{Documents: []*scippb.Document{{RelativePath: "a.go", Occurrences: occs(2, "s"),
		Symbols: []*scippb.SymbolInformation{{Symbol: "s", Relationships: rel(2)}, {Symbol: "t"}}}, {RelativePath: "b.go"}}}
	if _, _, err := decode(sciptest.Bytes(t, ok), lim); err != nil {
		t.Errorf("counts at the limits: %v", err)
	}
}

func TestDecodeRefusesMoreSymbolsThanTheLimitOnceDefinitionsAreConverted(t *testing.T) {
	var occs []*scippb.Occurrence
	for i := range 3 {
		occs = append(occs, &scippb.Occurrence{Range: []int32{int32(i), 0, 1}, Symbol: "d" + strconv.Itoa(i),
			SymbolRoles: int32(scippb.SymbolRole_Definition)})
	}
	x := &scippb.Index{Documents: []*scippb.Document{{RelativePath: "a.go", Occurrences: occs,
		Symbols: []*scippb.SymbolInformation{{Symbol: "s"}}}}}
	lim := model.Limits{Documents: 2, Symbols: 2, Occurrences: 3, Relationships: 2}
	_, _, err := decode(sciptest.Bytes(t, x), lim)
	if err == nil || !strings.Contains(err.Error(), "more than the limit of 2 symbols") {
		t.Fatalf("decode err = %v, want one naming the limit of 2 symbols", err)
	}
}

func TestConvertSkipsAPathWindowsCannotHold(t *testing.T) {
	paths := []string{"aux.go", "pkg/com1.go", "a:x.go", "a.go:x", "dir/a:x.go", "a\x00b.go", "a\nb.go", "a\x7fb.go",
		"nul", "con.txt", "pkg/aux.go", `pkg\com1.go`, "LPT9.go", "nul.", "com\u00b2.go"}
	for _, p := range paths {
		t.Run(strconv.Quote(p), func(t *testing.T) {
			x := sciptest.Index()
			x.Documents = append(x.Documents, &scippb.Document{RelativePath: p})
			got, skipped, err := Convert(x)
			if err != nil || skipped.Count != 1 || !slices.Equal(skipped.Paths, []string{strconv.Quote(p)}) {
				t.Fatalf("Convert: skipped %+v, err %v, want one quoted skip", skipped, err)
			}
			diff(t, got, wantFixture())
		})
	}
}

// An index is untrusted, and its text reaches a terminal in an error: a path holding a
// right-to-left override must come out quoted, never raw.
func TestConvertErrorsQuoteTheDocumentPath(t *testing.T) {
	const hostile = "a\u202egp.go"
	cases := []struct {
		name   string
		break_ func(x *scippb.Index)
	}{
		{"symbol information without a symbol", func(x *scippb.Index) { x.Documents[0].Symbols[0].Symbol = "" }},
		{"malformed occurrence", func(x *scippb.Index) { x.Documents[0].Occurrences[0].Range = []int32{1, 2} }},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			x := sciptest.Index()
			x.Documents[0].RelativePath = hostile
			c.break_(x)
			_, _, err := Convert(x)
			if err == nil {
				t.Fatal("no error")
			}
			if strings.ContainsAny(err.Error(), "\x1b\u202e") {
				t.Fatalf("err holds a raw escape or override: %q", err.Error())
			}
			if !strings.Contains(err.Error(), strconv.Quote(hostile)) {
				t.Fatalf("err = %q, want the path quoted as %s", err, strconv.Quote(hostile))
			}
		})
	}
}

func TestDecodeStopsAtTheFirstDocumentOverTheLimit(t *testing.T) {
	x := &scippb.Index{Documents: []*scippb.Document{{RelativePath: "a.go"}, {RelativePath: "b.go"}}}
	data := sciptest.Bytes(t, x)
	data = protowire.AppendTag(data, 2, protowire.BytesType)
	data = protowire.AppendBytes(data, []byte{0xff})
	_, _, err := decode(data, model.Limits{Documents: 1, Symbols: 10, Occurrences: 10, Relationships: 10})
	if err == nil || !strings.Contains(err.Error(), "limit of 1 documents") {
		t.Fatalf("err = %v, want the document limit before decoding the later malformed document", err)
	}
}

func wireOrderIndex(t testing.TB) []byte {
	t.Helper()
	x := sciptest.Index()
	x.ExternalSymbols = append(x.ExternalSymbols, &scippb.SymbolInformation{Symbol: sciptest.Add, DisplayName: "external name"})
	x.Documents = append(x.Documents, &scippb.Document{RelativePath: "pkg/a.go", Occurrences: []*scippb.Occurrence{{Symbol: sciptest.Add, Range: []int32{20, 0, 3}}}}, &scippb.Document{RelativePath: "../outside.go"})
	data := sciptest.Bytes(t, &scippb.Index{ExternalSymbols: x.ExternalSymbols})
	data = append(data, sciptest.Bytes(t, &scippb.Index{Documents: x.Documents})...)
	data = append(data, sciptest.Bytes(t, &scippb.Index{Metadata: &scippb.Metadata{ToolInfo: &scippb.ToolInfo{Name: x.Metadata.ToolInfo.Name}}})...)
	data = append(data, sciptest.Bytes(t, &scippb.Index{Metadata: &scippb.Metadata{ToolInfo: &scippb.ToolInfo{Version: x.Metadata.ToolInfo.Version}, ProjectRoot: x.Metadata.ProjectRoot}})...)
	data = protowire.AppendTag(data, 100, protowire.BytesType)
	data = protowire.AppendBytes(data, []byte("unknown field"))
	return data
}

func TestDecodePreservesWireOrderCompatibility(t *testing.T) {
	data := wireOrderIndex(t)
	var x scippb.Index
	if err := proto.Unmarshal(data, &x); err != nil {
		t.Fatal(err)
	}
	want, skipped, err := Convert(&x)
	if err != nil {
		t.Fatal(err)
	}
	got, gotSkipped, err := Decode(data)
	if err != nil {
		t.Fatal(err)
	}
	diff(t, got, want)
	if !reflect.DeepEqual(gotSkipped, skipped) {
		t.Fatalf("skipped = %+v, want %+v", gotSkipped, skipped)
	}
}

func TestDecodeRefusesInvalidFieldLengths(t *testing.T) {
	for _, data := range [][]byte{append(protowire.AppendVarint(nil, uint64(protowire.MaxValidNumber+1)<<3), 0), {0x12, 0x80}, {0x12, 0xff, 0xff, 0xff, 0xff, 0x7f}, {0x12, 2, 0}, {0x12, 1, 0xff}} {
		if _, _, err := Decode(data); err == nil {
			t.Fatalf("accepted malformed index %x", data)
		}
	}
}

func TestDecodeAcceptsAnOverlongFieldTag(t *testing.T) {
	data := sciptest.Bytes(t, sciptest.Index())
	data = append([]byte{data[0] | 0x80, 0}, data[1:]...)
	got, _, err := Decode(data)
	if err != nil {
		t.Fatal(err)
	}
	diff(t, got, wantFixture())
}

func TestDecodeCountsItemsAcrossSkippedAndMergedDocuments(t *testing.T) {
	for _, kind := range []string{"symbols", "occurrences", "relationships"} {
		t.Run(kind, func(t *testing.T) {
			x := &scippb.Index{}
			for _, path := range []string{"a.go", "a.go", "../outside.go"} {
				d := &scippb.Document{RelativePath: path}
				switch kind {
				case "symbols":
					d.Symbols = []*scippb.SymbolInformation{{Symbol: "s"}}
				case "occurrences":
					d.Occurrences = []*scippb.Occurrence{{Range: []int32{0, 0, 1}}}
				case "relationships":
					d.Symbols = []*scippb.SymbolInformation{{Symbol: "s", Relationships: []*scippb.Relationship{{Symbol: "t"}}}}
				}
				x.Documents = append(x.Documents, d)
			}
			lim := model.Limits{Documents: 3, Symbols: 3, Occurrences: 3, Relationships: 3}
			switch kind {
			case "symbols":
				lim.Symbols = 2
			case "occurrences":
				lim.Occurrences = 2
			case "relationships":
				lim.Relationships = 2
			}
			_, _, err := decode(sciptest.Bytes(t, x), lim)
			if err == nil || !strings.Contains(err.Error(), "limit of 2 "+kind) {
				t.Fatalf("err = %v, want cumulative %s limit", err, kind)
			}
		})
	}
}

func TestDecodeMergesExplicitlyEmptyMetadataFields(t *testing.T) {
	data := sciptest.Bytes(t, sciptest.Index())
	tool := protowire.AppendTag(nil, 1, protowire.BytesType)
	tool = protowire.AppendString(tool, "")
	metadata := protowire.AppendTag(nil, 2, protowire.BytesType)
	metadata = protowire.AppendBytes(metadata, tool)
	data = protowire.AppendTag(data, 1, protowire.BytesType)
	data = protowire.AppendBytes(data, metadata)
	got, _, err := Decode(data)
	if err != nil {
		t.Fatal(err)
	}
	want := wantFixture()
	want.Tool.Name = ""
	diff(t, got, want)
}

func TestDecodeVisitorErrorsKeepTheirMessage(t *testing.T) {
	for _, tc := range []struct {
		name  string
		bad   *scippb.Document
		limit int
		want  string
	}{
		{"limit", &scippb.Document{RelativePath: "c.go"}, 2, "the SCIP index has more than the limit of 2 documents"},
		{"conversion", &scippb.Document{RelativePath: "c.go", Symbols: []*scippb.SymbolInformation{{}}}, 3, `document "c.go": symbol information 0 has no symbol`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			x := &scippb.Index{Documents: []*scippb.Document{{RelativePath: "a.go"}, {RelativePath: "b.go"}, tc.bad}}
			idx, skipped, err := decode(sciptest.Bytes(t, x), model.Limits{Documents: tc.limit, Symbols: 10, Occurrences: 10, Relationships: 10})
			if err == nil || err.Error() != tc.want {
				t.Fatalf("err = %v, want %q", err, tc.want)
			}
			if idx != nil || skipped.Count != 0 {
				t.Fatal("failed decoding returned a partial result")
			}
		})
	}
}

func TestDecodeAcceptsAnOverlongDocumentLength(t *testing.T) {
	data := overlongDocumentLength(t)
	var x scippb.Index
	if err := proto.Unmarshal(data, &x); err != nil {
		t.Fatal(err)
	}
	want, _, err := Convert(&x)
	if err != nil {
		t.Fatal(err)
	}
	got, _, err := Decode(data)
	if err != nil {
		t.Fatal(err)
	}
	diff(t, got, want)
}

func overlongDocumentLength(t testing.TB) []byte {
	t.Helper()
	payload, err := proto.Marshal(&scippb.Document{RelativePath: "a.go"})
	if err != nil {
		t.Fatal(err)
	}
	return append([]byte{0x12, byte(len(payload)) | 0x80, 0}, payload...)
}

func TestDecodeKnownFieldsWithOtherWireTypes(t *testing.T) {
	for num := protowire.Number(1); num <= 3; num++ {
		for _, typ := range []protowire.Type{protowire.VarintType, protowire.Fixed32Type, protowire.Fixed64Type, protowire.StartGroupType} {
			data := protowire.AppendTag(nil, num, typ)
			switch typ {
			case protowire.VarintType:
				data = protowire.AppendVarint(data, 1)
			case protowire.Fixed32Type:
				data = protowire.AppendFixed32(data, 1)
			case protowire.Fixed64Type:
				data = protowire.AppendFixed64(data, 1)
			case protowire.StartGroupType:
				data = protowire.AppendTag(data, num, protowire.EndGroupType)
			}
			data = append(data, sciptest.Bytes(t, sciptest.Index())...)
			var x scippb.Index
			if err := proto.Unmarshal(data, &x); err != nil {
				t.Fatal(err)
			}
			want, skipped, err := Convert(&x)
			if err != nil {
				t.Fatal(err)
			}
			got, gotSkipped, err := Decode(data)
			if err != nil {
				t.Fatalf("field %d type %d: %v", num, typ, err)
			}
			diff(t, got, want)
			if !reflect.DeepEqual(gotSkipped, skipped) {
				t.Fatal("skipped differs")
			}
		}
	}
}

func TestConvertRefusesDifferentSpellingsOfOnePath(t *testing.T) {
	for _, spelling := range []string{`pkg\a.go`, "pkg/./a.go", "pkg//a.go", "pkg/sub/../a.go"} {
		t.Run(spelling, func(t *testing.T) {
			for _, reverse := range []bool{false, true} {
				x := sciptest.Index()
				alias := &scippb.Document{RelativePath: spelling,
					Symbols:     []*scippb.SymbolInformation{{Symbol: "local 0", DisplayName: "different"}},
					Occurrences: []*scippb.Occurrence{{Symbol: "local 0", Range: []int32{0, 0, 1}, SymbolRoles: int32(scippb.SymbolRole_Definition)}}}
				x.Documents = append(x.Documents, alias)
				if reverse {
					x.Documents[0], x.Documents[2] = x.Documents[2], x.Documents[0]
				}
				if _, _, err := Convert(x); err == nil || !strings.Contains(err.Error(), "different spellings") {
					t.Fatalf("err = %v, want a path spelling collision", err)
				}
			}
		})
	}
}

func TestConvertDoesNotValidateSkippedContents(t *testing.T) {
	for _, d := range []*scippb.Document{
		{RelativePath: "../symbol.go", Symbols: []*scippb.SymbolInformation{{}}},
		{RelativePath: "../range.go", Occurrences: []*scippb.Occurrence{{Symbol: "s", Range: []int32{-1, 0, 1}}}},
		{RelativePath: "../enclosing.go", Occurrences: []*scippb.Occurrence{{Symbol: "s", Range: []int32{0, 0, 1}, EnclosingRange: []int32{1}}}},
		{Symbols: []*scippb.SymbolInformation{{}}},
		{Occurrences: []*scippb.Occurrence{{Symbol: "s", Range: []int32{-1, 0, 1}}}},
	} {
		x := sciptest.Index()
		x.Documents = append(x.Documents, d)
		got, skipped, err := Convert(x)
		if err != nil || skipped.Count != 1 {
			t.Fatalf("skipped %+v, err %v", skipped, err)
		}
		diff(t, got, wantFixture())
	}
}

func TestConvertKeepsReferencesToASkippedDefinition(t *testing.T) {
	const symbol = "outside."
	for _, c := range []struct {
		path     string
		external bool
	}{{"../outside.go", false}, {"../outside.go", true}, {"", false}, {"", true}} {
		external := c.external
		x := &scippb.Index{Documents: []*scippb.Document{
			{RelativePath: c.path, Symbols: []*scippb.SymbolInformation{{Symbol: symbol, DisplayName: "discarded"}},
				Occurrences: []*scippb.Occurrence{{Symbol: symbol, Range: []int32{0, 0, 1}, SymbolRoles: int32(scippb.SymbolRole_Definition)}}},
			{RelativePath: "kept.go", Occurrences: []*scippb.Occurrence{{Symbol: symbol, Range: []int32{1, 0, 1}}}},
		}}
		want := &model.Index{Documents: []model.Document{{Path: "kept.go", Occurrences: []model.Occurrence{{Symbol: symbol, Range: rng(1, 0, 1, 1), Roles: model.RoleReference}}}}}
		if external {
			x.ExternalSymbols = []*scippb.SymbolInformation{{Symbol: symbol, DisplayName: "external"}}
			want.Symbols = []model.Symbol{{ID: symbol, DisplayName: "external"}}
		}
		got, skipped, err := Convert(x)
		if err != nil || skipped.Count != 1 {
			t.Fatalf("skipped %+v, err %v", skipped, err)
		}
		diff(t, got, want)
	}
}

func TestSkippedPathsAreBoundedAndQuoted(t *testing.T) {
	for _, p := range []string{"../short.go", "../" + strings.Repeat("x", 194), "../" + strings.Repeat("x", 195), "../" + strings.Repeat("x", 196), "../" + strings.Repeat("x", 1000), "../" + strings.Repeat("\x1b\n\"\\", 1000), "../" + strings.Repeat("\u754c", 1000), "../" + strings.Repeat("\xff", 1000)} {
		var skipped Skipped
		skipped.add(p)
		q := skipped.Paths[0]
		if len(q) > 200 {
			t.Fatalf("quoted path is %d bytes, want at most 200", len(q))
		}
		raw, err := strconv.Unquote(q)
		if err != nil {
			t.Fatalf("invalid quoted path %q: %v", q, err)
		}
		if len(strconv.Quote(p)) <= 200 {
			if raw != p {
				t.Fatalf("short path changed to %q", raw)
			}
		} else if !strings.HasSuffix(raw, "...") || !strings.HasPrefix(p, strings.TrimSuffix(raw, "...")) {
			t.Fatalf("truncated path %q is not a marked prefix", raw)
		}
	}
}

func TestConvertClassifiesPathsBeforeDiscardingContents(t *testing.T) {
	for _, p := range []string{"x:y.go", `\\server\share\x.go`, `\\?\C:\x`, "pkg/..", ""} {
		t.Run(strconv.Quote(p), func(t *testing.T) {
			x := sciptest.Index()
			x.Documents = append(x.Documents, &scippb.Document{RelativePath: p,
				Symbols: []*scippb.SymbolInformation{{}}})
			got, skipped, err := Convert(x)
			if err != nil || skipped.Count != 1 || !slices.Equal(skipped.Paths, []string{strconv.Quote(p)}) {
				t.Fatalf("Convert: skipped %+v, err %v, want one skip", skipped, err)
			}
			diff(t, got, wantFixture())
		})
	}
}

func TestConvertOnlySkipsKnownPathRefusals(t *testing.T) {
	unexpected := errors.New("unexpected path refusal")
	for _, refusal := range []error{fmt.Errorf("wrapped: %w", model.ErrUnsafeName), unexpected} {
		x := &scippb.Index{Documents: []*scippb.Document{{RelativePath: "x:y.go"}}}
		called := false
		got, skipped, err := convert(x, func(p string) error {
			called = true
			if p != "x:y.go" {
				t.Fatalf("checked path %q, want x:y.go", p)
			}
			return refusal
		})
		if !called {
			t.Fatal("relative colon path was classified as outside the project")
		}
		if errors.Is(refusal, model.ErrUnsafeName) {
			if err != nil || skipped.Count != 1 || !slices.Equal(skipped.Paths, []string{`"x:y.go"`}) || len(got.Documents) != 0 {
				t.Fatalf("known refusal: got %v, skipped %+v, err %v", got, skipped, err)
			}
		} else if !errors.Is(err, unexpected) || err.Error() != "document 0: unexpected path refusal" || got != nil || skipped.Count != 0 {
			t.Fatalf("unknown refusal: got %v, skipped %+v, err %v", got, skipped, err)
		}
	}
}

func TestConvertSkipsAComponentWindowsRewritesOrCannotHold(t *testing.T) {
	for _, p := range []string{"a.go ", "pkg./a.go", `pkg \a.go`, "what?.go", "a*.go", "a<b>.go", `a"b.go`, "a|b.go"} {
		t.Run(strconv.Quote(p), func(t *testing.T) {
			x := sciptest.Index()
			// Contents that would fail the import or add entries if the document were kept.
			x.Documents = append(x.Documents, &scippb.Document{RelativePath: p,
				Symbols:     []*scippb.SymbolInformation{{}, {Symbol: "scip-go gomod m v1 `m`/Skipped()."}},
				Occurrences: []*scippb.Occurrence{{Symbol: "scip-go gomod m v1 `m`/Skipped().", Range: []int32{1, 0, 4}, SymbolRoles: 1}}})
			got, skipped, err := Convert(x)
			if err != nil || skipped.Count != 1 || !slices.Equal(skipped.Paths, []string{strconv.Quote(p)}) {
				t.Fatalf("Convert: skipped %+v, err %v, want one quoted skip", skipped, err)
			}
			diff(t, got, wantFixture())
		})
	}
}

func TestConvertKeepsPortableNames(t *testing.T) {
	for p, want := range map[string]string{"my dir/a b.go": "my dir/a b.go", ".hidden/x.tar.gz": ".hidden/x.tar.gz",
		"./pkg/./b.go": "pkg/b.go", "[id].ts": "[id].ts"} {
		got, skipped, err := Convert(&scippb.Index{Documents: []*scippb.Document{{RelativePath: p}}})
		if err != nil || skipped.Count != 0 || len(got.Documents) != 1 || got.Documents[0].Path != want {
			t.Errorf("Convert(%q): got %v, skipped %+v, err %v, want %q kept", p, got, skipped, err, want)
		}
	}
}

func TestConvertSkipsADriveLikePathOnEverySystem(t *testing.T) {
	for _, p := range []string{"1:/a.go", `1:\a.go`, "?:/a.go"} {
		x := sciptest.Index()
		x.Documents = append(x.Documents, &scippb.Document{RelativePath: p})
		got, skipped, err := Convert(x)
		if err != nil || skipped.Count != 1 || !slices.Equal(skipped.Paths, []string{strconv.Quote(p)}) {
			t.Fatalf("Convert(%q): skipped %+v, err %v, want one quoted skip", p, skipped, err)
		}
		diff(t, got, wantFixture())
	}
}
