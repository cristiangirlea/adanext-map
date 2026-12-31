// Package store keeps adamap's model per commit under <repo>/.adamap/<commit>/: header.json, which
// says what the store holds and in which format, and store.json.gz, the model as gzip-compressed
// JSON. .adamap/latest names the commit written last.
package store

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/cristiangirlea/adanext-map/internal/model"
)

// FormatVersion is the store format this adamap writes and the newest it reads.
const FormatVersion = 1

// DirName is the directory under the repository root that holds the stores.
const DirName = ".adamap"

const (
	headerFile = "header.json"
	storeFile  = "store.json.gz"
	latestFile = "latest"

	gitignoreFile = ".gitignore"
)

// Header describes a store. Fields are only added, with omitempty.
type Header struct {
	Format int `json:"format"`
	// Adamap is the version of adamap that wrote the store.
	Adamap      string       `json:"adamap"`
	Commit      string       `json:"commit"`
	Dirty       bool         `json:"dirty,omitempty"`
	Indexer     model.Tool   `json:"indexer"`
	ProjectRoot string       `json:"project_root,omitempty"`
	Created     time.Time    `json:"created"`
	Counts      model.Counts `json:"counts"`
}

// Dir is the directory of commit's store in repo.
func Dir(repo, commit string) string { return filepath.Join(repo, DirName, commit) }

// CheckCommit accepts a full commit hash: 40 (SHA-1) or 64 (SHA-256) lower-case hex digits. The
// commit names a directory, so nothing else may pass.
func CheckCommit(c string) error {
	if len(c) != 40 && len(c) != 64 || strings.Trim(c, "0123456789abcdef") != "" {
		return fmt.Errorf("commit %q is not a full commit hash (40 or 64 lower-case hex digits)", c)
	}
	return nil
}

// Write stores idx for h.Commit in repo and points latest at it, returning the store's directory.
// It fills in h.Format and h.Counts. Each file is replaced atomically, and header.json goes last:
// a store without one is incomplete and does not load. The model is encoded as it is compressed,
// one element at a time (encodeIndex).
func Write(repo string, h Header, idx *model.Index) (string, error) {
	if err := CheckCommit(h.Commit); err != nil {
		return "", err
	}
	h.Format = FormatVersion
	h.Counts = idx.Counts()
	dir := Dir(repo, h.Commit)
	if err := checkDirs(repo, dir); err != nil {
		return "", err
	}
	if err := os.MkdirAll(filepath.Join(repo, DirName), 0o755); err != nil {
		return "", err
	}
	// Before the commit's directory, so a refused .gitignore leaves no empty one behind.
	if err := ensureGitignore(filepath.Join(repo, DirName)); err != nil {
		return "", err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	if err := os.Remove(filepath.Join(dir, headerFile)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return "", err
	}
	err := writeAtomic(dir, storeFile, func(w io.Writer) error {
		gz := gzip.NewWriter(w)
		if err := encodeIndex(gz, idx); err != nil {
			return err
		}
		return gz.Close()
	})
	if err != nil {
		return "", err
	}
	header, err := json.MarshalIndent(h, "", "  ")
	if err != nil {
		return "", err
	}
	if err := writeAtomic(dir, headerFile, writeBytes(append(header, '\n'))); err != nil {
		return "", err
	}
	if err := writeAtomic(filepath.Join(repo, DirName), latestFile, writeBytes([]byte(h.Commit+"\n"))); err != nil {
		return "", err
	}
	return dir, nil
}

// checkDirs refuses a store directory that is a symbolic link or not a directory: a cloned
// repository can commit `.adamap` as a link, and writing through it would leave the repository.
// A directory that does not exist yet is fine.
func checkDirs(repo, dir string) error {
	for _, d := range []string{filepath.Join(repo, DirName), dir} {
		fi, err := os.Lstat(d)
		switch {
		case errors.Is(err, fs.ErrNotExist):
		case err != nil:
			return err
		case fi.Mode()&fs.ModeSymlink != 0:
			return fmt.Errorf("%s is a symbolic link: adamap will not read or write a store through one", d)
		case !fi.IsDir():
			return fmt.Errorf("%s is not a directory", d)
		}
	}
	return nil
}

// ensureGitignore gives dir a .gitignore of `*` unless it has one, so the stores show up in no
// repository's `git status` and cannot be committed by mistake. An existing file is the user's and
// is left as it is; a link, or anything but a regular file, is refused, as git does not read one.
func ensureGitignore(dir string) error {
	path := filepath.Join(dir, gitignoreFile)
	fi, err := os.Lstat(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return createNew(dir, gitignoreFile, []byte("*\n"))
	case err != nil:
		return err
	case fi.Mode()&fs.ModeSymlink != 0:
		return fmt.Errorf("%s is a symbolic link: adamap will not write a store beside one", path)
	case !fi.Mode().IsRegular():
		return fmt.Errorf("%s is not a regular file", path)
	}
	return nil
}

// createNew writes content to dir/name only if nothing is there: the file is completed under a
// temporary name first, so a reader never sees half of it, and then published without replacing
// whatever appeared at the path since the caller looked.
func createNew(dir, name string, content []byte) error {
	tmp, err := writeTemp(dir, name, gitignoreMode, writeBytes(content))
	if err != nil {
		return err
	}
	defer os.Remove(tmp)
	return publishNew(tmp, filepath.Join(dir, name), content)
}

// publishNew links tmp to path, which fails if path exists; a file already there is the user's and
// counts as success. A filesystem that cannot link gets the same guarantee from an exclusive create.
func publishNew(tmp, path string, content []byte) error {
	err := os.Link(tmp, path)
	if err == nil || errors.Is(err, fs.ErrExist) {
		return nil
	}
	f, openErr := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, gitignoreMode)
	if errors.Is(openErr, fs.ErrExist) {
		return nil
	}
	if openErr != nil {
		return fmt.Errorf("%w (and %v)", err, openErr)
	}
	// The exclusive create made this file, so on a failed write it is ours to remove: left behind,
	// a short file would pass for the user's own next time.
	_, werr := f.Write(content)
	if cerr := f.Close(); werr == nil {
		werr = cerr
	}
	if werr != nil {
		os.Remove(path)
		return werr
	}
	return nil
}

func writeBytes(b []byte) func(io.Writer) error {
	return func(w io.Writer) error { _, err := w.Write(b); return err }
}

// writeAtomic writes name in dir through a temporary file in the same directory, renamed into
// place once complete, so a reader sees the old file or the new one, never half of one.
func writeAtomic(dir, name string, write func(io.Writer) error) error {
	tmp, err := writeTemp(dir, name, 0o600, write)
	if err != nil {
		return err
	}
	if err := os.Rename(tmp, filepath.Join(dir, name)); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}

// gitignoreMode is an ordinary file's mode: git reads the .gitignore like any tracked file. The
// umask applies, as no chmod follows the create.
const gitignoreMode = 0o644

// writeTemp writes name's content to a synced temporary file in dir, created with perm, and returns
// its path.
func writeTemp(dir, name string, perm fs.FileMode, write func(io.Writer) error) (tmp string, err error) {
	f, err := createTemp(dir, name, perm)
	if err != nil {
		return "", err
	}
	defer func() {
		if err != nil {
			f.Close()
			os.Remove(f.Name())
		}
	}()
	if err = write(f); err != nil {
		return "", fmt.Errorf("write %s: %w", name, err)
	}
	if err = f.Sync(); err != nil {
		return "", err
	}
	if err = f.Close(); err != nil {
		return "", err
	}
	return f.Name(), nil
}

// createTemp is os.CreateTemp with a mode of the caller's choice; CreateTemp always uses 0600.
func createTemp(dir, name string, perm fs.FileMode) (*os.File, error) {
	for range 10000 {
		path := filepath.Join(dir, "."+name+"."+strconv.FormatUint(rand.Uint64(), 36)+".tmp")
		f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE|os.O_EXCL, perm)
		if !errors.Is(err, fs.ErrExist) {
			return f, err
		}
	}
	return nil, fmt.Errorf("no free temporary name for %s in %s", name, dir)
}

// ErrReplaced is a file swapped between its check and its open; a second read can succeed.
var ErrReplaced = errors.New("was replaced while it was opened, so what was read is not the file that was checked: run it again")

// MaxLoadBytes is how much Load decompresses before giving up: a repository can carry a planted
// store.json.gz that inflates without end.
const MaxLoadBytes = 4 << 30

// Load reads commit's store from repo. Besides the bytes it decompresses, it bounds how many
// documents, symbols, occurrences and relationships it builds (model.DefaultLimits): a few MB of
// gzip of `{},` would otherwise become gigabytes of structs.
func Load(repo, commit string) (Header, *model.Index, error) {
	return load(repo, commit, MaxLoadBytes, model.DefaultLimits())
}

// LoadLimited is Load with a limit on the decompressed bytes it reads.
func LoadLimited(repo, commit string, limit int64) (Header, *model.Index, error) {
	return load(repo, commit, limit, model.DefaultLimits())
}

func load(repo, commit string, limit int64, lim model.Limits) (Header, *model.Index, error) {
	if err := CheckCommit(commit); err != nil {
		return Header{}, nil, err
	}
	dir := Dir(repo, commit)
	if err := checkDirs(repo, dir); err != nil {
		return Header{}, nil, err
	}
	data, err := readHeader(filepath.Join(dir, headerFile))
	if errors.Is(err, fs.ErrNotExist) {
		return Header{}, nil, fmt.Errorf("no store for commit %s in %s: run `adamap index`", commit, repo)
	}
	if err != nil {
		return Header{}, nil, err
	}
	var h Header
	if err := json.Unmarshal(data, &h); err != nil {
		return Header{}, nil, fmt.Errorf("%s: %w; rebuild it with `adamap index`", filepath.Join(dir, headerFile), err)
	}
	switch {
	case h.Format < 1:
		return Header{}, nil, fmt.Errorf("%s has no format version: rebuild it with `adamap index`", dir)
	case h.Format > FormatVersion:
		need := "a newer adamap"
		if h.Adamap != "" {
			need = "adamap " + strconv.Quote(h.Adamap) + " or later"
		}
		return Header{}, nil, fmt.Errorf("the store in %s is format %d; this adamap reads format %d: "+
			"use %s, or rebuild it with `adamap index`", dir, h.Format, FormatVersion, need)
	case h.Commit != commit:
		return Header{}, nil, fmt.Errorf("the store in %s says it is commit %q: rebuild it with `adamap index`", dir, h.Commit)
	}
	// The header's counts are a cheap first check, not the bound: the stream is counted as it is read.
	// Its relationships are not counted, so that limit is only ever met in the stream.
	if err := lim.Check(h.Counts, 0); err != nil {
		return Header{}, nil, fmt.Errorf("%s: the store has %w: rebuild it with `adamap index`", filepath.Join(dir, headerFile), err)
	}
	f, err := openRegular(filepath.Join(dir, storeFile))
	if err != nil {
		return Header{}, nil, err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return Header{}, nil, fmt.Errorf("%s: %w", filepath.Join(dir, storeFile), err)
	}
	idx, err := decodeIndex(&limitedReader{r: gz, left: limit, limit: limit}, lim)
	if err != nil {
		return Header{}, nil, fmt.Errorf("%s: %w", filepath.Join(dir, storeFile), err)
	}
	for i, d := range idx.Documents {
		if err := checkPath(d.Path); err != nil {
			return Header{}, nil, fmt.Errorf("%s: document %d: %w", filepath.Join(dir, storeFile), i, err)
		}
		for j, s := range d.Locals {
			if err := checkDefinition(s); err != nil {
				return Header{}, nil, fmt.Errorf("%s: document %d local %d: %w", filepath.Join(dir, storeFile), i, j, err)
			}
		}
	}
	for i, s := range idx.Symbols {
		if err := checkDefinition(s); err != nil {
			return Header{}, nil, fmt.Errorf("%s: symbol %d: %w", filepath.Join(dir, storeFile), i, err)
		}
	}
	return h, idx, nil
}

// checkDefinition checks the path of s's definition, when it has one.
func checkDefinition(s model.Symbol) error {
	if s.Definition == nil {
		return nil
	}
	return checkPath(s.Definition.Path)
}

// checkPath is model.CheckPath, saying how to replace a store whose adamap still kept such a name.
func checkPath(p string) error {
	err := model.CheckPath(p)
	if errors.Is(err, model.ErrUnsafeName) {
		return fmt.Errorf("%w; rebuild it with `adamap index`", err)
	}
	return err
}

// maxHeaderBytes is the largest header.json Load reads; a real one is a few hundred bytes.
const maxHeaderBytes = 1 << 20

// openRegular opens path unless it is not a regular file, or a link to one: a cloned repository can
// commit a store file as a symbolic link to a device or to a file outside itself. What was opened
// must still be regular; the identity check also detects replacements where the OS supports it.
// Unix opens are nonblocking so a swapped-in FIFO can be refused without waiting for a writer.
func openRegular(path string) (*os.File, error) {
	fi, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	// Cache Windows' lazy file identity before opening can observe a replacement.
	if !os.SameFile(fi, fi) {
		return nil, fmt.Errorf("%s: could not determine the checked file's identity", path)
	}
	if !fi.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a regular file: adamap will not read a store through a link or a device", path)
	}
	f, err := openFile(path)
	if err != nil {
		return nil, err
	}
	opened, err := f.Stat()
	if err == nil && !opened.Mode().IsRegular() {
		err = fmt.Errorf("%s is not a regular file", path)
	}
	if err == nil && !os.SameFile(fi, opened) {
		err = fmt.Errorf("%s %w", path, ErrReplaced)
	}
	if err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}

// readHeader reads header.json, at most maxHeaderBytes of it.
func readHeader(path string) ([]byte, error) {
	f, err := openRegular(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxHeaderBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxHeaderBytes {
		return nil, fmt.Errorf("%s is larger than %d bytes: rebuild the store with `adamap index`", path, maxHeaderBytes)
	}
	return data, nil
}

// limitedReader reads at most left bytes of r and fails, rather than reporting EOF, past that.
type limitedReader struct {
	r     io.Reader
	left  int64
	limit int64
}

func (l *limitedReader) Read(p []byte) (int, error) {
	if l.left <= 0 {
		// Only more data is an error: a store of exactly the limit is fine.
		var one [1]byte
		if n, _ := l.r.Read(one[:]); n > 0 {
			return 0, fmt.Errorf("decompresses to more than the limit of %d bytes", l.limit)
		}
		return 0, io.EOF
	}
	if int64(len(p)) > l.left {
		p = p[:l.left]
	}
	n, err := l.r.Read(p)
	l.left -= int64(n)
	return n, err
}

// openFile opens a store file; tests replace it to make the open fail or to open another file.
var openFile = openStoreFile

// Latest is the commit whose store was written last in repo.
func Latest(repo string) (string, error) {
	if err := checkDirs(repo, filepath.Join(repo, DirName)); err != nil {
		return "", err
	}
	path := filepath.Join(repo, DirName, latestFile)
	f, err := openRegular(path)
	if errors.Is(err, fs.ErrNotExist) {
		return "", fmt.Errorf("no store in %s yet: run `adamap index` (%w)", repo, err)
	}
	if err != nil {
		return "", err
	}
	defer f.Close()
	// One byte past the limit tells a file of exactly the limit from a longer one.
	data, err := io.ReadAll(io.LimitReader(f, maxLatestBytes+1))
	if err != nil {
		return "", err
	}
	if len(data) > maxLatestBytes {
		return "", fmt.Errorf("%s is longer than %d bytes, so it is not a commit: run `adamap index`", path, maxLatestBytes)
	}
	c := string(bytes.TrimSpace(data))
	if err := CheckCommit(c); err != nil {
		shown := c
		if len(shown) > maxQuotedBytes {
			shown = shown[:maxQuotedBytes] + "..."
		}
		return "", fmt.Errorf("%s holds %q, which is not a commit: run `adamap index`", path, shown)
	}
	return c, nil
}

const (
	// maxLatestBytes is how much of .adamap/latest Latest reads; a commit and a newline fit in 65.
	maxLatestBytes = 128
	// maxQuotedBytes is how much of a bad latest an error quotes.
	maxQuotedBytes = 40
)
