// Package pack selects complete Go function declarations or signatures
// from an explicitly supplied, revision-bound set of source files.
package pack

import (
	"cmp"
	"crypto/sha256"
	"fmt"
	"go/ast"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/cristiangirlea/adanext-map/internal/model"
	"github.com/cristiangirlea/adanext-map/internal/rank"
)

// Request limits include path labels and separators.
type Request struct {
	Task          string
	Bytes, Tokens int
}

// Item describes one exact excerpt. First and Last are inclusive physical
// lines starting at one. From:To in the file and Start:End in Rendered are
// zero-based half-open byte ranges, both excluding the path label.
type Item struct {
	ID, Path, Reason string
	First, Last      int
	From, To         int
	Start, End       int
	Body             bool
	SourceDigest     [sha256.Size]byte
}

type Result struct {
	Revision, Status, Reason string
	Items                    []Item
	Rendered                 string
	Digest                   [sha256.Size]byte
}

type candidate struct {
	id, path, name, recv, pkg string
	score                     float64
	file                      *sourceFile
	fn                        *ast.FuncDecl
}

func candidates(idx *model.Index, src map[string]string, words []string) []*candidate {
	defs := map[string]*model.Location{}
	packages := map[string]string{}
	for _, s := range idx.Symbols {
		if s.Kind == "Package" {
			packages[s.ID] = s.DisplayName
		}
		if s.Definition != nil {
			defs[s.ID] = s.Definition
		}
	}
	// The store keeps the first location. A shared ID (notably init)
	// needs the other definition occurrences checked before citing it.
	for _, d := range idx.Documents {
		for _, o := range d.Occurrences {
			if first := defs[o.Symbol]; first != nil && o.Roles.Has(model.RoleDefinition) &&
				(first.Path != d.Path || first.Range != o.Range) {
				defs[o.Symbol] = nil
			}
		}
	}
	var out []*candidate
	for _, f := range rank.Rank(idx, words).Files {
		if !strings.HasSuffix(f.Path, ".go") {
			continue
		}
		var file *sourceFile
		claimed := make(map[*ast.FuncDecl]*candidate)
		for _, s := range f.Symbols {
			if s.Kind != "Function" && s.Kind != "Method" && s.Kind != "" {
				continue
			}
			i := strings.LastIndexByte(s.ID, '(')
			if i < 0 || !strings.HasSuffix(s.ID, ").") {
				continue
			}
			desc := s.ID[:i]
			j := strings.LastIndexAny(desc, " /")
			recv, name, method := strings.Cut(desc[j+1:], "#")
			if !method {
				name, recv = recv, ""
			}
			// SCIP quotes names outside its ASCII identifier alphabet.
			// Neither backticks nor escapes occur inside a Go identifier.
			name, recv = strings.Trim(name, "`"), strings.Trim(recv, "`")
			if name != s.Name || method && s.Kind == "Function" || !method && s.Kind == "Method" {
				continue
			}
			if file == nil {
				file = parse(f.Path, src[f.Path])
			}
			c := &candidate{id: s.ID, path: f.Path, name: name, recv: recv, pkg: file.pkg, score: s.Score, file: file}
			if c.pkg == "" && j > 0 && desc[j] == '/' {
				base := strings.Trim(desc[strings.LastIndexAny(desc[:j], " /")+1:j], "`")
				c.pkg = cmp.Or(packages[desc[:j+1]], base)
			}
			if def := defs[s.ID]; def != nil {
				c.fn = file.declaration(c, def.Range)
			}
			if c.fn != nil {
				// Two distinct symbol IDs cannot both own the same declaration.
				if other := claimed[c.fn]; other != nil {
					other.fn, c.fn = nil, nil
				} else {
					claimed[c.fn] = c
				}
			}
			out = append(out, c)
		}
	}
	slices.SortFunc(out, func(a, b *candidate) int {
		return cmp.Or(cmp.Compare(b.score, a.score), strings.Compare(a.path, b.path), strings.Compare(a.id, b.id))
	})
	return out
}

// A task must name a function or an inflection of its name. Ranking orders
// equal alternatives but cannot turn one of them into a unique answer.
func (c *candidate) relevance(words []string) int {
	name := strings.ToLower(c.name)
	recv, pkg := strings.ToLower(c.recv), strings.ToLower(c.pkg)
	best := 0
	for _, word := range words {
		if i := strings.LastIndexByte(word, '.'); i >= 0 {
			owner := word[:i]
			if word[i+1:] == name && (owner == recv || recv == "" && owner == pkg || recv != "" && owner == pkg+"."+recv) {
				return 4
			}
			continue
		}
		if word == name {
			best = 2
			continue
		}
		if len(name) >= 3 {
			// A verb can double its last consonant, as in "stopping".
			for _, suffix := range []string{"ed", "ing"} {
				stem, ok := strings.CutSuffix(word, suffix)
				if ok && (stem == name || stem+"e" == name || stem == name+name[len(name)-1:]) {
					best = max(best, 1)
				}
			}
		}
	}
	if best > 0 && (len(recv) > 1 && slices.Contains(words, recv) || len(pkg) > 1 && slices.Contains(words, pkg)) {
		best++
	}
	return best
}

// Match Go test discovery syntactically, allowing import aliases for testing.
func (c *candidate) isTest() bool {
	suffix, ok := strings.CutPrefix(c.name, "Test")
	next, _ := utf8.DecodeRuneInString(suffix)
	fn := c.fn
	if !strings.HasSuffix(c.path, "_test.go") || !ok || unicode.IsLower(next) ||
		fn.Recv != nil || fn.Type.TypeParams != nil || fn.Type.Results.NumFields() != 0 || fn.Type.Params.NumFields() != 1 {
		return false
	}
	ptr, ok := fn.Type.Params.List[0].Type.(*ast.StarExpr)
	if !ok {
		return false
	}
	switch t := ptr.X.(type) {
	case *ast.Ident:
		return t.Name == "T"
	case *ast.SelectorExpr:
		return t.Sel.Name == "T"
	}
	return false
}

// related follows direct references only. Inbound evidence is limited
// to tests of the target. Dependencies are shown as signatures.
func related(idx *model.Index, all []*candidate, target *candidate) (tests, deps []*candidate) {
	testFiles := make(map[string]*sourceFile)
	byID := make(map[string]*candidate)
	for _, c := range all {
		if c == target || c.fn == nil {
			continue
		}
		if c.isTest() {
			testFiles[c.path] = c.file
		} else {
			byID[c.id] = c
		}
	}
	incoming := make(map[*ast.FuncDecl]bool)
	outgoing := make(map[*candidate]bool)
	for _, d := range idx.Documents {
		file := testFiles[d.Path]
		if d.Path != target.path && file == nil {
			continue
		}
		for _, o := range d.Occurrences {
			if !o.Roles.Has(model.RoleReference) {
				continue
			}
			if file != nil && o.Symbol == target.id {
				incoming[file.enclosing(target.name, o.Range)] = true
			}
			if c := byID[o.Symbol]; d.Path == target.path && c != nil && target.file.enclosing(c.name, o.Range) == target.fn {
				outgoing[c] = true
			}
		}
	}
	for _, c := range all {
		if c.fn != nil && incoming[c.fn] && c.isTest() {
			tests = append(tests, c)
		} else if outgoing[c] {
			deps = append(deps, c)
		}
	}
	return tests, deps
}

func (r *Result) add(c *candidate, req Request, body bool, reason string) bool {
	if c.fn == nil || body && c.fn.Body == nil {
		return false
	}
	x := c.excerpt(body)
	label := fmt.Sprintf("%s:%d\n", x.Path, x.First)
	if len(r.Items) > 0 {
		label = "\n" + label
	}
	x.Reason = reason
	x.Start = len(r.Rendered) + len(label)
	x.End = x.Start + (x.To - x.From)
	if x.End > req.Bytes || (x.End+3)/4 > req.Tokens {
		return false
	}
	r.Rendered += label + c.file.text[x.From:x.To]
	r.Items = append(r.Items, x)
	return true
}

// Select takes a trusted index with its expected snapshot digest. Source
// and index must remain immutable for the call. No paths are opened.
func Select(idx *model.Index, expected string, src map[string]string, req Request) (r Result) {
	r.Revision = expected
	defer func() { r.Digest = sha256.Sum256([]byte(r.Rendered)) }()
	if expected == "" || revision(src) != expected {
		r.Status = "stale"
		return
	}
	if idx == nil {
		r.Status = "partial"
		r.Reason = "index unavailable"
		return
	}
	words := strings.FieldsFunc(strings.ToLower(req.Task), func(r rune) bool {
		return r != '.' && r != '_' && !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
	for i, w := range words {
		words[i] = strings.Trim(w, ".")
	}
	var targets []*candidate
	best := 0
	all := candidates(idx, src, words)
	for _, c := range all {
		n := c.relevance(words)
		if n == 0 || n < best {
			continue
		}
		if n > best {
			best = n
			targets = nil
		}
		targets = append(targets, c)
	}
	if len(targets) == 0 {
		r.Status = "no match"
		return
	}
	if len(targets) > 1 {
		r.Status = "ambiguous"
		for _, c := range targets {
			if !r.add(c, req, false, "alternative") {
				r.Reason = "incomplete alternatives"
			}
		}
		return
	}
	c := targets[0]
	if c.fn == nil {
		r.Status = "partial"
		r.Reason = "declaration unavailable"
		return
	}
	signature := slices.ContainsFunc(words, func(w string) bool {
		return w == "argument" || w == "arguments" || w == "parameter" || w == "parameters" || w == "signature"
	})
	r.Status = "complete"
	if signature || !r.add(c, req, true, "target") {
		if !r.add(c, req, false, "target") {
			r.Status = "budget exhausted"
			return
		}
		if !signature {
			r.Status = "partial"
			r.Reason = "body exceeds budget"
			if c.fn.Body == nil {
				r.Reason = "body unavailable"
			}
		}
		return
	}
	if !slices.Contains(words, "test") || strings.HasSuffix(c.path, "_test.go") {
		return
	}
	tests, deps := related(idx, all, c)
	if len(tests) != 1 {
		r.Status = "partial"
		r.Reason = "test unavailable"
		return
	}
	if !r.add(tests[0], req, true, "referencing test") {
		r.Status = "partial"
		r.Reason = "test exceeds budget"
		return
	}
	for _, dep := range deps {
		r.add(dep, req, false, "direct reference")
	}
	return
}
