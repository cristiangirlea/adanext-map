package pack

import (
	"crypto/sha256"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"path"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/cristiangirlea/adanext-map/internal/model"
)

// The snapshot is a sorted sequence of path NUL source NUL. Neither part
// may contain the delimiter. Check all files before extracting any evidence.
func revision(src map[string]string) string {
	h := sha256.New()
	for _, p := range slices.Sorted(maps.Keys(src)) {
		if model.CheckPath(p) != nil || path.Clean(p) != p || p == "." || strings.Contains(p, "\\") ||
			!utf8.ValidString(p) || strings.ContainsFunc(p, func(r rune) bool { return unicode.In(r, unicode.Cf, unicode.Zl, unicode.Zp) }) ||
			!utf8.ValidString(src[p]) || strings.ContainsRune(src[p], 0) {
			return ""
		}
		fmt.Fprintf(h, "%s%c%s%c", p, 0, src[p], 0)
	}
	return fmt.Sprintf("%x", h.Sum(nil))
}

type sourceFile struct {
	text      string
	pkg       string
	digest    [sha256.Size]byte
	positions *token.FileSet
	tree      *ast.File
	idents    map[string][]*ast.Ident
	funcs     []*ast.FuncDecl
}

func parse(p, text string) *sourceFile {
	f := &sourceFile{text: text, positions: token.NewFileSet(), digest: sha256.Sum256([]byte(text))}
	tree, err := parser.ParseFile(f.positions, p, text, parser.SkipObjectResolution)
	if tree != nil && tree.Name != nil {
		f.pkg = tree.Name.Name
	}
	if err == nil {
		f.tree = tree
		for _, decl := range tree.Decls {
			if fn, ok := decl.(*ast.FuncDecl); ok {
				f.funcs = append(f.funcs, fn)
			}
		}
	}
	return f
}

// Use physical lines and UTF-8 byte columns, even after a //line directive.
func (f *sourceFile) position(p token.Pos) token.Position { return f.positions.PositionFor(p, false) }

func (f *sourceFile) nameRange(id *ast.Ident) model.Range {
	a, b := f.position(id.Pos()), f.position(id.End())
	return model.Range{StartLine: a.Line - 1, StartCol: a.Column - 1, EndLine: b.Line - 1, EndCol: b.Column - 1}
}

func receiver(fn *ast.FuncDecl) string {
	if fn.Recv == nil {
		return ""
	}
	if len(fn.Recv.List) != 1 {
		return "?"
	}
	t := fn.Recv.List[0].Type
	for {
		switch v := t.(type) {
		case *ast.Ident:
			return v.Name
		case *ast.StarExpr:
			t = v.X
		case *ast.ParenExpr:
			t = v.X
		case *ast.IndexExpr:
			t = v.X
		case *ast.IndexListExpr:
			t = v.X
		default:
			return "?"
		}
	}
}

// Go method descriptors end in Receiver#Name(). A missing name range
// needs a unique declaration including the receiver, never a name alone.
func (f *sourceFile) declaration(c *candidate, r model.Range) *ast.FuncDecl {
	var found *ast.FuncDecl
	for _, fn := range f.funcs {
		if fn.Name.Name != c.name || receiver(fn) != c.recv {
			continue
		}
		if found != nil || r != (model.Range{}) && f.nameRange(fn.Name) != r {
			return nil
		}
		found = fn
	}
	return found
}

// A document-level reference alone cannot identify its enclosing function.
// Without a range require a unique identifier in the entire file.
func (c *candidate) references(name string, r model.Range) bool {
	if c.fn.Body == nil {
		return false
	}
	f := c.file
	if f.idents == nil {
		f.idents = make(map[string][]*ast.Ident)
		ast.Inspect(f.tree, func(n ast.Node) bool {
			if id, ok := n.(*ast.Ident); ok {
				f.idents[id.Name] = append(f.idents[id.Name], id)
			}
			return true
		})
	}
	ids := f.idents[name]
	for _, id := range ids {
		if r == (model.Range{}) && len(ids) == 1 || f.nameRange(id) == r {
			return id.Pos() > c.fn.Body.Pos() && id.End() < c.fn.Body.End()
		}
	}
	return false
}

func (c *candidate) excerpt(body bool) Item {
	fn := c.fn
	start, end := fn.Name.Pos(), fn.Type.End()
	if fn.Recv != nil {
		start = fn.Recv.Pos()
	}
	if body {
		start, end = fn.Pos(), fn.End()
	}
	a, b := c.file.position(start), c.file.position(end)
	return Item{ID: c.id, Path: c.path, First: a.Line, Last: b.Line, From: a.Offset, To: b.Offset, SourceDigest: c.file.digest, Body: body}
}
