package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"path"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/cristiangirlea/adanext-map/internal/model"
	"github.com/cristiangirlea/adanext-map/internal/pack"
)

// The command accepts a small, preselected snapshot, never a path to a store.
const (
	packVersion    = 1
	packMaxInput   = 8 << 20
	packMaxIndex   = 2 << 20
	packMaxSources = 2 << 20
	packMaxTask    = 4096
	packMaxBytes   = 64 << 10
	packMaxTokens  = packMaxBytes / 4
	packMaxOutput  = 1 << 20
	packMaxFiles   = 512
	packMaxValues  = 65536
	packMaxDepth   = 10
)

type packRequest struct {
	Version  int               `json:"version"`
	Revision string            `json:"revision"`
	IndexSHA string            `json:"index_sha256"`
	Index    string            `json:"index"`
	Sources  map[string]string `json:"sources"`
	Task     string            `json:"task"`
	Bytes    int               `json:"bytes"`
	Tokens   int               `json:"tokens"`
}

type packReply struct {
	Version  int           `json:"version"`
	Revision string        `json:"revision"`
	IndexSHA string        `json:"index_sha256"`
	Status   string        `json:"status"`
	Reason   string        `json:"reason"`
	Rendered string        `json:"rendered"`
	Digest   string        `json:"digest"`
	Items    []packExcerpt `json:"items"`
}

type packExcerpt struct {
	ID           string `json:"id"`
	Path         string `json:"path"`
	Reason       string `json:"reason"`
	First        int    `json:"first"`
	Last         int    `json:"last"`
	From         int    `json:"from"`
	To           int    `json:"to"`
	Start        int    `json:"start"`
	End          int    `json:"end"`
	Body         bool   `json:"body"`
	SourceDigest string `json:"source_digest"`
}

func runPack(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	const usage = "usage: adamap pack\nRead one version 1 JSON request from stdin. See docs/pack.md."
	if len(args) == 1 && (args[0] == "-h" || args[0] == "--help") {
		fmt.Fprintln(stdout, usage)
		return 0
	}
	if len(args) != 0 {
		fmt.Fprintln(stderr, usage)
		return 2
	}
	raw, err := io.ReadAll(io.LimitReader(stdin, packMaxInput+1))
	var req packRequest
	if err != nil || len(raw) > packMaxInput || !decodePackJSON(raw, &req) || !req.valid() {
		fmt.Fprintln(stderr, "adamap pack: invalid request")
		return 2
	}
	data, err := base64.StdEncoding.Strict().DecodeString(req.Index)
	if err != nil || len(data) == 0 || len(data) > packMaxIndex || strings.ContainsAny(req.Index, "\r\n") {
		fmt.Fprintln(stderr, "adamap pack: invalid index encoding")
		return 2
	}
	result := pack.Result{Status: "stale", Reason: "index digest mismatch", Digest: sha256.Sum256(nil)}
	if req.IndexSHA == fmt.Sprintf("%x", sha256.Sum256(data)) {
		var idx model.Index
		if !decodePackJSON(data, &idx) || !validPackIndex(&idx) {
			fmt.Fprintln(stderr, "adamap pack: invalid index")
			return 2
		}
		result = pack.Select(&idx, req.Revision, req.Sources, pack.Request{Task: req.Task, Bytes: req.Bytes, Tokens: req.Tokens})
	}
	reply := packReply{
		Version: packVersion, Revision: req.Revision, IndexSHA: req.IndexSHA,
		Status: result.Status, Reason: result.Reason, Rendered: result.Rendered,
		Digest: fmt.Sprintf("%x", result.Digest), Items: make([]packExcerpt, 0, len(result.Items)),
	}
	for _, x := range result.Items {
		reply.Items = append(reply.Items, packExcerpt{
			ID: x.ID, Path: x.Path, Reason: x.Reason, First: x.First, Last: x.Last,
			From: x.From, To: x.To, Start: x.Start, End: x.End, Body: x.Body, SourceDigest: fmt.Sprintf("%x", x.SourceDigest),
		})
	}
	// Metadata and JSON escapes count toward the wire limit. Never clip a reply.
	var wire bytes.Buffer
	if err := writeJSON(&wire, reply, func(e *json.Encoder) { e.SetEscapeHTML(false) }); err != nil || wire.Len() > packMaxOutput {
		fmt.Fprintln(stderr, "adamap pack: response too large")
		return 1
	}
	if n, err := stdout.Write(wire.Bytes()); err != nil || n != wire.Len() {
		fmt.Fprintln(stderr, "adamap pack: write failed")
		return 1
	}
	return 0
}

func (r *packRequest) valid() bool {
	hex := func(s string) bool { return len(s) == 2*sha256.Size && strings.Trim(s, "0123456789abcdef") == "" }
	if r.Version != packVersion || !hex(r.Revision) || !hex(r.IndexSHA) || strings.TrimSpace(r.Task) == "" ||
		len(r.Task) > packMaxTask || strings.ContainsRune(r.Task, 0) || r.Bytes <= 0 || r.Bytes > packMaxBytes ||
		r.Tokens <= 0 || r.Tokens > packMaxTokens || len(r.Sources) == 0 || len(r.Sources) > packMaxFiles {
		return false
	}
	total := 0
	for _, s := range r.Sources {
		total += len(s)
	}
	return total <= packMaxSources
}

func validPackIndex(idx *model.Index) bool {
	if len(idx.Documents) == 0 || len(idx.Documents) > packMaxFiles {
		return false
	}
	paths := make(map[string]bool)
	for _, d := range idx.Documents {
		if model.CheckPath(d.Path) != nil || path.Clean(d.Path) != d.Path || d.Path == "." || strings.Contains(d.Path, "\\") || paths[d.Path] {
			return false
		}
		paths[d.Path] = true
	}
	validRange := func(r model.Range) bool {
		return r.StartLine >= 0 && r.StartCol >= 0 && r.EndCol >= 0 && (r.EndLine > r.StartLine || r.EndLine == r.StartLine && r.EndCol >= r.StartCol)
	}
	symbolsOK := func(symbols []model.Symbol) bool {
		ids := make(map[string]bool)
		for _, s := range symbols {
			if s.ID == "" || ids[s.ID] {
				return false
			}
			ids[s.ID] = true
			for _, rel := range s.Relationships {
				if rel.Symbol == "" || !(rel.Implementation || rel.Reference || rel.TypeDefinition) {
					return false
				}
			}
			if def := s.Definition; def != nil && (!paths[def.Path] || !validRange(def.Range)) {
				return false
			}
		}
		return true
	}
	for _, d := range idx.Documents {
		if !symbolsOK(d.Locals) {
			return false
		}
		for _, o := range d.Occurrences {
			const roles = model.RoleDefinition | model.RoleReference | model.RoleImport | model.RoleWrite | model.RoleRead
			if o.Roles&^roles != 0 || o.Roles.Has(model.RoleDefinition) == o.Roles.Has(model.RoleReference) {
				return false
			}
			if o.Symbol == "" || !validRange(o.Range) || o.Enclosing != nil && !validRange(*o.Enclosing) {
				return false
			}
		}
	}
	return symbolsOK(idx.Symbols)
}

// encoding/json merges duplicate keys, accepts case aliases and replaces invalid
// Unicode. Reject these before decoding any paths, source bytes or index spans.
// Count values first so many tiny empty objects cannot inflate into structs.
func decodePackJSON(raw []byte, dst any) bool {
	if !utf8.Valid(raw) || !json.Valid(raw) || !validPackEscapes(raw) {
		return false
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	values := 0
	var visit func(int, bool) bool
	visit = func(depth int, sourceMap bool) bool {
		values++
		if depth > packMaxDepth || values > packMaxValues {
			return false
		}
		tok, err := dec.Token()
		if err != nil || tok == nil {
			return false
		}
		open, isContainer := tok.(json.Delim)
		if !isContainer {
			return true
		}
		var seen map[string]bool
		if open == '{' {
			seen = make(map[string]bool)
		}
		for dec.More() {
			key := ""
			if open == '{' {
				field, err := dec.Token()
				s, ok := field.(string)
				if err != nil || !ok || seen[s] || sourceMap && len(seen) >= packMaxFiles {
					return false
				}
				if !sourceMap && strings.Trim(s, "abcdefghijklmnopqrstuvwxyz_0123456789") != "" {
					return false
				}
				seen[s] = true
				key = s
			}
			if !visit(depth+1, depth == 0 && key == "sources") {
				return false
			}
		}
		_, err = dec.Token()
		return err == nil
	}
	if !visit(0, false) {
		return false
	}
	strict := json.NewDecoder(bytes.NewReader(raw))
	strict.DisallowUnknownFields()
	return strict.Decode(dst) == nil
}

// json.Valid guarantees every Unicode escape has exactly four hex digits.
func validPackEscapes(raw []byte) bool {
	for i := 0; i < len(raw); i++ {
		if raw[i] != '\\' {
			continue
		}
		i++
		if raw[i] != 'u' {
			continue
		}
		u, _ := strconv.ParseUint(string(raw[i+1:i+5]), 16, 16)
		i += 4
		if u < 0xd800 || u > 0xdfff {
			continue
		}
		if u >= 0xdc00 || !bytes.HasPrefix(raw[i+1:], []byte(`\u`)) {
			return false
		}
		low, _ := strconv.ParseUint(string(raw[i+3:i+7]), 16, 16)
		if low < 0xdc00 || low > 0xdfff {
			return false
		}
		i += 6
	}
	return true
}
