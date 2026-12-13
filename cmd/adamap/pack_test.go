package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"testing"
)

const sampleIndex = `{"tool":{"name":"fixture"},"documents":[{"path":"p.go"}],"symbols":[{"id":"p/Read().","kind":"Function","display_name":"Read","definition":{"path":"p.go","range":{}}}]}`
const sampleText = "package p\r\nfunc Read() string { return \"café\" }\r\n"

func packSHA(s string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(s))) }

func sampleRequest(idx string) map[string]any {
	return map[string]any{
		"version": 1, "task": "Read", "bytes": 512, "tokens": 128,
		"revision":     packSHA("p.go\x00" + sampleText + "\x00"),
		"index_sha256": packSHA(idx), "index": base64.StdEncoding.EncodeToString([]byte(idx)),
		"sources": map[string]string{"p.go": sampleText},
	}
}

func requestJSON(t *testing.T, data map[string]any) string {
	t.Helper()
	b, err := json.Marshal(data)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// Use real process streams and main's dispatch. The child has no repository.
func TestPackProcess(t *testing.T) {
	if os.Getenv("ADAMAP_TEST_PACK_PROCESS") == "yes" {
		os.Args = []string{"adamap", "pack"}
		main()
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(exe, "-test.run=^TestPackProcess$")
	cmd.Env = append(os.Environ(), "ADAMAP_TEST_PACK_PROCESS=yes")
	cmd.Dir = t.TempDir()
	cmd.Stdin = strings.NewReader(requestJSON(t, sampleRequest(sampleIndex)))
	var diag bytes.Buffer
	cmd.Stderr = &diag
	out, err := cmd.Output()
	if err != nil || diag.Len() != 0 {
		t.Fatalf("process %v: %s", err, diag.String())
	}
	const rendered = "p.go:2\nfunc Read() string { return \"café\" }"
	want := map[string]any{
		"version": 1, "revision": packSHA("p.go\x00" + sampleText + "\x00"), "index_sha256": packSHA(sampleIndex),
		"status": "complete", "reason": "", "rendered": rendered, "digest": packSHA(rendered),
		"items": []any{map[string]any{
			"id": "p/Read().", "path": "p.go", "reason": "target", "first": 2, "last": 2,
			"from": 11, "to": len(sampleText) - 2, "start": 7, "end": len(rendered), "body": true,
			"source_digest": packSHA(sampleText),
		}},
	}
	var got map[string]any
	if err := json.Unmarshal(out, &got); err != nil || requestJSON(t, got) != requestJSON(t, want) || bytes.Count(out, []byte("\n")) != 1 {
		t.Fatalf("unexpected evidence %s (%v)", out, err)
	}
	if files, err := os.ReadDir(cmd.Dir); err != nil || len(files) > 0 {
		t.Errorf("workspace changed %v %v", files, err)
	}
}

func TestPackCLIHelp(t *testing.T) {
	var out, diag bytes.Buffer
	if code := run([]string{"pack", "-h"}, &out, &diag); code != 0 || !strings.Contains(out.String(), "adamap pack") || diag.Len() != 0 {
		t.Errorf("help %d %q %q", code, out.String(), diag.String())
	}
	out.Reset()
	if code := run([]string{"pack", "private-data"}, &out, &diag); code != 2 || out.Len() != 0 || strings.Contains(diag.String(), "private-data") {
		t.Errorf("arguments %d %q %q", code, out.String(), diag.String())
	}
}

func runPackJSON(t *testing.T, data map[string]any) map[string]any {
	t.Helper()
	var out, diag bytes.Buffer
	raw := requestJSON(t, data)
	if code := runPack(nil, strings.NewReader(raw), &out, &diag); code != 0 || diag.Len() != 0 {
		t.Fatalf("pack: %d %q", code, diag.String())
	}
	var got map[string]any
	if err := json.Unmarshal(out.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	return got
}

func TestPackStatus(t *testing.T) {
	for _, tc := range []struct {
		key          string
		value        any
		status, text string
	}{
		{"task", "Missing", "no match", ""},
		{"bytes", 1, "budget exhausted", ""},
		{"tokens", 4, "budget exhausted", ""},
		{"bytes", 20, "partial", "p.go:2\nRead() string"},
		{"revision", packSHA("different"), "stale", ""},
		{"index_sha256", packSHA("different"), "stale", ""},
		{"sources", map[string]string{"p.go": "changed"}, "stale", ""},
	} {
		data := sampleRequest(sampleIndex)
		data[tc.key] = tc.value
		got := runPackJSON(t, data)
		if got["status"] != tc.status || got["rendered"] != tc.text || got["digest"] != packSHA(tc.text) {
			t.Errorf("%s: %+v", tc.key, got)
		}
		items, ok := got["items"].([]any)
		if !ok || tc.text == "" && len(items) > 0 || tc.text != "" && (len(items) != 1 || items[0].(map[string]any)["body"] != false) {
			t.Errorf("items %v", items)
		}
	}
	idx := `{"documents":[{"path":"p.go"},{"path":"q.go"}],"symbols":[{"id":"p/Read().","definition":{"path":"p.go"}},{"id":"q/Read().","definition":{"path":"q.go"}}]}`
	data := sampleRequest(idx)
	got := runPackJSON(t, data)
	if got["status"] != "ambiguous" || got["reason"] != "incomplete alternatives" || got["rendered"] != "p.go:2\nRead() string" {
		t.Errorf("ambiguous %v", got)
	}
	data["task"] = "q.Read"
	if got := runPackJSON(t, data); got["status"] != "partial" || got["rendered"] != "" {
		t.Errorf("missing source %v", got)
	}
}

func refusePack(t *testing.T, input string) {
	t.Helper()
	var out, diag bytes.Buffer
	if code := runPack(nil, strings.NewReader(input), &out, &diag); code != 2 || out.Len() != 0 || diag.Len() == 0 || diag.Len() > 100 || strings.Contains(diag.String(), "private-data") {
		t.Fatalf("unsafe failure: %d, stdout length %d, stderr %.100q", code, out.Len(), diag.String())
	}
}

func TestPackMalformed(t *testing.T) {
	raw := requestJSON(t, sampleRequest(sampleIndex))
	for _, input := range []string{"", "null", "{}", raw + raw, raw + "private-data",
		`{"task":"private-data",` + raw[1:], `{"Task":"private-data",` + raw[1:],
		`{"repo":"private-data",` + raw[1:],
		strings.Replace(raw, `"p.go":`, `"p.go":"private-data","p.go":`, 1),
		strings.Replace(raw, `"p.go":`, `"p.go":null,"q.go":`, 1),
		strings.Replace(raw, "Read", "\xff", 1), strings.Replace(raw, "Read", `\udc00`, 1),
		strings.Repeat(" ", (8<<20)+1) + raw,
	} {
		refusePack(t, input)
	}
	for key, vals := range map[string][]any{
		"version": {2, "1"}, "task": {" ", "private-data\x00", strings.Repeat("a", 4097)},
		"bytes": {-1, 0, 65537}, "tokens": {0, 16385},
		"index_sha256": {"", strings.Repeat("z", 64)}, "revision": {strings.Repeat("A", 64)},
		"index": {"private-data!", ""}, "sources": {nil, map[string]string{}, map[string]string{"p.go": strings.Repeat("a", 2<<20+1)}},
	} {
		for _, val := range vals {
			d := sampleRequest(sampleIndex)
			d[key] = val
			refusePack(t, requestJSON(t, d))
		}
		d := sampleRequest(sampleIndex)
		delete(d, key)
		refusePack(t, requestJSON(t, d))
	}
	for _, idx := range []string{"{}", "null", sampleIndex + " true", sampleIndex + strings.Repeat(" ", 2<<20),
		`{"symbols":[],` + sampleIndex[1:], `{"documents":[{"path":"../private-data"}]}`,
		`{"documents":[{"path":"p.go"},{"path":"p.go"}]}`,
		strings.Replace(sampleIndex, `"range":{}`, `"range":{"start_line":-1}`, 1),
		strings.Replace(sampleIndex, `"definition":{"path":"p.go"`, `"definition":{"path":"../private-data"`, 1),
		strings.Replace(sampleIndex, `"id":`, `"ID":`, 1),
		strings.Replace(sampleIndex, `"id":`, `"private-data":`, 1),
		`{"documents":[` + strings.Repeat(`{},`, 70000) + `{}]}`,
	} {
		refusePack(t, requestJSON(t, sampleRequest(idx)))
	}
}

type packFailure struct{}

func (packFailure) Read([]byte) (int, error)  { return 0, fmt.Errorf("private-data") }
func (packFailure) Write([]byte) (int, error) { return 0, fmt.Errorf("private-data") }

func TestPackStreamFailures(t *testing.T) {
	var diag bytes.Buffer
	if code := runPack(nil, packFailure{}, io.Discard, &diag); code == 0 || strings.Contains(diag.String(), "private-data") {
		t.Errorf("read %d %s", code, diag.String())
	}
	diag.Reset()
	if code := runPack(nil, strings.NewReader(requestJSON(t, sampleRequest(sampleIndex))), packFailure{}, &diag); code == 0 || strings.Contains(diag.String(), "private-data") {
		t.Errorf("write %d %s", code, diag.String())
	}
	idx := strings.Replace(sampleIndex, "p/Read().", strings.Repeat("x", 1<<20)+"/Read().", 1)
	diag.Reset()
	var out bytes.Buffer
	if code := runPack(nil, strings.NewReader(requestJSON(t, sampleRequest(idx))), &out, &diag); code != 1 || out.Len() != 0 || diag.String() != "adamap pack: response too large\n" {
		t.Errorf("oversized reply: %d %d %s", code, out.Len(), diag.String())
	}
}

func TestPackUnicode(t *testing.T) {
	raw := requestJSON(t, sampleRequest(sampleIndex))
	raw = strings.Replace(raw, `"Read"`, `"Read \ud83d\ude08"`, 1)
	var out, diag bytes.Buffer
	if code := runPack(nil, strings.NewReader(raw), &out, &diag); code != 0 || diag.Len() > 0 || !strings.Contains(out.String(), "complete") {
		t.Errorf("UTF-16 pair %d %s %s", code, out.String(), diag.String())
	}
}

func TestPackJSONValueBudget(t *testing.T) {
	var dst []int
	if decodePackJSON([]byte("["+strings.Repeat("0,", 65535)+"0]"), &dst) {
		t.Fatal("oversized flat list decoded")
	}
	if decodePackJSON([]byte(strings.Repeat("[", 12)+"0"+strings.Repeat("]", 12)), new(any)) {
		t.Fatal("overdeep value accepted")
	}
}

func TestPackRequestBounds(t *testing.T) {
	data := sampleRequest(sampleIndex)
	data["bytes"], data["tokens"] = 65536, 16384
	data["task"] = "Read" + strings.Repeat(" ", 4092)
	data["index"] = base64.StdEncoding.EncodeToString([]byte(sampleIndex + strings.Repeat(" ", (2<<20)-len(sampleIndex))))
	data["index_sha256"] = packSHA(sampleIndex + strings.Repeat(" ", (2<<20)-len(sampleIndex)))
	files := map[string]string{"p.go": sampleText, "q.go": strings.Repeat(" ", (2<<20)-len(sampleText))}
	for i := 0; i < 510; i++ {
		files[fmt.Sprintf("extra%d.go", i)] = ""
	}
	data["sources"] = files
	data["revision"] = packSHA("changed")
	request := requestJSON(t, data)
	request += strings.Repeat(" ", (8<<20)-len(request))
	var out, diag bytes.Buffer
	if code := runPack(nil, strings.NewReader(request), &out, &diag); code != 0 || !strings.Contains(out.String(), `"status":"stale"`) {
		t.Fatalf("boundary request: %d %q %q", code, out.String(), diag.String())
	}
	refusePack(t, request+" ")
	files["extra.go"] = ""
	refusePack(t, requestJSON(t, data))
}

func TestPackInvalidOccurrence(t *testing.T) {
	for _, o := range []string{`{"symbol":"p/Read().","roles":0}`, `{"symbol":"p/Read().","roles":64}`, `{"symbol":"p/Read().","roles":65}`, `{"symbol":"p/Read().","roles":66}`, `{"symbol":"p/Read().","roles":3}`, `{"symbol":"","roles":1}`, `{"symbol":"p/Read().","roles":2,"range":{"end_col":-1}}`} {
		idx := strings.Replace(sampleIndex, `"documents":[{`, `"documents":[{"occurrences":[`+o+`],`, 1)
		refusePack(t, requestJSON(t, sampleRequest(idx)))
	}
}

func TestPackUnsafeSource(t *testing.T) {
	d := sampleRequest(sampleIndex)
	for _, p := range []string{"../p.go", "/p.go", "p/../p.go", "C:/p.go", "CON", "p\\q.go"} {
		d["sources"] = map[string]string{p: sampleText}
		d["revision"] = packSHA(p + "\x00" + sampleText + "\x00")
		got := runPackJSON(t, d)
		if got["status"] != "stale" || got["rendered"] != "" {
			t.Errorf("%s: %v", p, got)
		}
	}
}

func TestPackRelationships(t *testing.T) {
	for _, rel := range []string{`{"reference":true}`, `{"symbol":"","reference":true}`, `{"symbol":"external"}`} {
		for _, idx := range []string{
			strings.Replace(sampleIndex, `"id":`, `"relationships":[`+rel+`],"id":`, 1),
			strings.Replace(sampleIndex, `"documents":[{`, `"documents":[{"locals":[{"id":"local 1","relationships":[`+rel+`]}],`, 1),
		} {
			refusePack(t, requestJSON(t, sampleRequest(idx)))
		}
	}
	for _, kind := range []string{"reference", "implementation", "type_definition"} {
		idx := strings.Replace(sampleIndex, `"id":`, `"relationships":[{"symbol":"external","`+kind+`":true}],"id":`, 1)
		if got := runPackJSON(t, sampleRequest(idx)); got["status"] != "complete" {
			t.Errorf("%s: %v", kind, got)
		}
	}
}

func TestPackIDScopesAndRoles(t *testing.T) {
	for _, idx := range []string{
		strings.Replace(sampleIndex, `"symbols":[`, `"symbols":[{"id":"p/Read()."},`, 1),
		strings.Replace(sampleIndex, `"documents":[{`, `"documents":[{"locals":[{"id":"local 1"},{"id":"local 1"}],`, 1),
	} {
		refusePack(t, requestJSON(t, sampleRequest(idx)))
	}
	for _, r := range []int{1, 2} {
		idx := strings.Replace(sampleIndex, `"documents":[{`, fmt.Sprintf(`"documents":[{"path":"q.go","locals":[{"id":"local 1"}]},{"locals":[{"id":"local 1"}],"occurrences":[{"symbol":"p/Read().","roles":%d}],`, r), 1)
		if got := runPackJSON(t, sampleRequest(idx)); got["status"] != "complete" {
			t.Errorf("valid role %d: %v", r, got)
		}
	}
}

func TestPackReturnsReferencesWithExactSpans(t *testing.T) {
	idx := `{"documents":[
 {"path":"job.go","occurrences":[{"symbol":"p/Send().","roles":2}]},
 {"path":"d.go"},
 {"path":"t_test.go","occurrences":[{"symbol":"p/Start().","roles":2}]}],
 "symbols":[{"id":"p/Start().","definition":{"path":"job.go"}},
 {"id":"p/Send().","definition":{"path":"d.go"}},
 {"id":"p/TestA().","definition":{"path":"t_test.go"}}]}`
	files := map[string]string{
		"d.go":      "package p\nfunc Send() {}",
		"job.go":    "package p\nfunc Start() { Send() }",
		"t_test.go": "package p\nfunc TestA(t *testing.T) { Start() }",
	}
	data := sampleRequest(idx)
	data["revision"] = packSHA("d.go\x00" + files["d.go"] + "\x00job.go\x00" + files["job.go"] + "\x00t_test.go\x00" + files["t_test.go"] + "\x00")
	data["sources"] = files
	data["task"] = "test Start"
	got := runPackJSON(t, data)
	items := got["items"].([]any)
	if got["status"] != "complete" || len(items) != 3 {
		t.Fatalf("references: %v", got)
	}
	for i, path := range []string{"job.go", "t_test.go", "d.go"} {
		item := items[i].(map[string]any)
		text := []string{"func Start() { Send() }", "func TestA(t *testing.T) { Start() }", "Send()"}[i]
		reason := []string{"target", "referencing test", "direct reference"}[i]
		pos := func(k string) int { return int(item[k].(float64)) }
		id := []string{"p/Start().", "p/TestA().", "p/Send()."}[i]
		start := []int{9, 45, 89}[i]
		from := []int{10, 10, 15}[i]
		if item["id"] != id || pos("start") != start || pos("end") != start+len(text) || pos("from") != from || pos("to") != from+len(text) ||
			item["path"] != path || item["reason"] != reason || item["body"] != (i < 2) || item["source_digest"] != packSHA(files[path]) ||
			files[path][pos("from"):pos("to")] != text || got["rendered"].(string)[pos("start"):pos("end")] != text || pos("first") != 2 || pos("last") != 2 {
			t.Errorf("wrong span %d: %v", i, item)
		}
	}
}
