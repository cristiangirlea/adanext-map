package model

import (
	"errors"
	"strings"
	"testing"
)

func TestCountsIncludeLocalsAndEveryDocumentsOccurrences(t *testing.T) {
	x := &Index{
		Symbols: []Symbol{{ID: "a"}, {ID: "b"}},
		Documents: []Document{
			{Path: "a.go", Locals: []Symbol{{ID: "local 0"}}, Occurrences: make([]Occurrence, 3)},
			{Path: "b.go", Occurrences: make([]Occurrence, 2)},
		},
	}
	if got, want := x.Counts(), (Counts{Documents: 2, Symbols: 3, Occurrences: 5}); got != want {
		t.Fatalf("Counts() = %+v, want %+v", got, want)
	}
}

func TestRoleHasEveryRoleAsked(t *testing.T) {
	r := RoleReference | RoleRead
	if !r.Has(RoleRead) || !r.Has(RoleReference|RoleRead) {
		t.Errorf("%b lacks a role it has", r)
	}
	if r.Has(RoleDefinition) || r.Has(RoleRead|RoleWrite) {
		t.Errorf("%b has a role it lacks", r)
	}
}

func TestLimitsCheckNamesTheFirstCountOverItsLimit(t *testing.T) {
	l := Limits{Documents: 2, Symbols: 3, Occurrences: 4, Relationships: 5}
	if err := l.Check(Counts{Documents: 2, Symbols: 3, Occurrences: 4}, 5); err != nil {
		t.Fatalf("counts at the limits: %v", err)
	}
	for _, tc := range []struct {
		c    Counts
		rels int
		want string
	}{
		{Counts{Documents: 3}, 0, "more than the limit of 2 documents"},
		{Counts{Symbols: 4}, 0, "more than the limit of 3 symbols"},
		{Counts{Occurrences: 5}, 0, "more than the limit of 4 occurrences"},
		{Counts{}, 6, "more than the limit of 5 relationships"},
	} {
		if err := l.Check(tc.c, tc.rels); err == nil || err.Error() != tc.want {
			t.Errorf("Check(%+v, %d) = %v, want %q", tc.c, tc.rels, err, tc.want)
		}
	}
}

func TestCheckPathRefusesACharacterAFileNameCannotHold(t *testing.T) {
	for _, p := range []string{"a.go:x", "dir/a:x.go", "a:b", "a\x00b.go", "a\nb.go", "a\tb.go", "a\x1fb.go",
		"a\x7fb.go", "a\u0085b.go", "pkg/\x00"} {
		if err := CheckPath(p); err == nil {
			t.Errorf("CheckPath(%q) accepted it", p)
		}
	}
}

func TestDefaultLimitsFitALargeMonorepo(t *testing.T) {
	// A Rust workspace of 2,000 files measured about 20,000 occurrences per 17 files: 2.4 million.
	l := DefaultLimits()
	if err := l.Check(Counts{Documents: 2000, Symbols: 600_000, Occurrences: 2_400_000}, 600_000); err != nil {
		t.Fatalf("a 2,000 file Rust workspace is over the default limits: %v", err)
	}
}

func TestCheckPathAcceptsOrdinaryPaths(t *testing.T) {
	for _, p := range []string{"a.go", "pkg/a.go", `pkg\a.go`, "a b.go", "ünï/çode.go", "a-b_c.d.e", ".hidden"} {
		if err := CheckPath(p); err != nil {
			t.Errorf("CheckPath(%q) = %v, want it accepted", p, err)
		}
	}
}

func TestCheckPathRefusesAWindowsDeviceName(t *testing.T) {
	for _, p := range []string{"con", "nul", "prn", "aux", "com0", "com1", "com9", "lpt0", "lpt1", "lpt9",
		"con.txt", "aux.go", "NUL.tar.gz", "Com1.Go", "CON", "NuL", "pkg/nul.go", `pkg\nul.go`, "a/con/b.go",
		"nul.", "nul..", "nul ", "nul. .", "con .txt", "con. .go", "aux.",
		"com\u00b9", "COM\u00b2.go", "com\u00b3", "lpt\u00b9", "LPT\u00b2.txt", "lpt\u00b3",
		"conin$", "CONOUT$", "ConIn$.txt", "pkg/conout$.go", "conin$."} {
		if err := CheckPath(p); err == nil {
			t.Errorf("CheckPath(%q) accepted it", p)
		}
	}
}

func TestCheckPathAcceptsANameThatOnlyLooksLikeADevice(t *testing.T) {
	for _, p := range []string{"console.go", "nullable.go", "com10.go", "auxiliary/x.go", "com.go", "lpt.go",
		"prn1.go", "com\u00b90.go", "con-1.go", "nul x.go", ".nul", "x.con", "xcon", "com1x",
		"lpt10", "ccon.go", "nu.l", "conin", "conin$x", "conout.go", "xconin$"} {
		if err := CheckPath(p); err != nil {
			t.Errorf("CheckPath(%q) = %v, want it accepted", p, err)
		}
	}
}

func TestCheckPathClassifiesKnownUnsafeNames(t *testing.T) {
	for _, p := range []string{"aux.go", "pkg/com1.go", "a:x.go", "x:y.go", "a\x00b.go", "a\nb.go"} {
		if err := CheckPath(p); !errors.Is(err, ErrUnsafeName) {
			t.Errorf("CheckPath(%q) = %v, want ErrUnsafeName", p, err)
		}
	}
	for _, p := range []string{"", "../x.go", "/x.go", `C:\x.go`} {
		if err := CheckPath(p); err == nil || errors.Is(err, ErrUnsafeName) {
			t.Errorf("CheckPath(%q) = %v, want an unclassified refusal", p, err)
		}
	}
}

func TestCheckPathRefusesAComponentWindowsRewritesOrCannotHold(t *testing.T) {
	for _, p := range []string{"a.go ", "a.go.", "a.go. .", "dir /a.go", "dir./a.go", `dir.\a.go`, "...", ".. /x.go", ". /x.go", " ",
		"what?.go", "a*.go", "a<b.go", "a>b.go", `a"b.go`, "a|b.go", "pkg?/a.go", `pkg\a*.go`, "?", "*"} {
		if err := CheckPath(p); !errors.Is(err, ErrUnsafeName) {
			t.Errorf("CheckPath(%q) = %v, want ErrUnsafeName", p, err)
		}
	}
}

func TestCheckPathKeepsPortableSpacesDotsAndPunctuation(t *testing.T) {
	for _, p := range []string{"my dir/a b.go", " leading.go", ".github/ci.yml", "..hidden", "...x", "a..go", "a. b.go", "a.tar.gz",
		".", "./a.go", "a/./b.go", "a//b.go", "a/", "[id].ts", "(group)/page.tsx", "$x.go", "a'b.go", "a;b,c=d.go", "a%20b.go",
		"a\u00a0", "a\uff1f.go"} {
		if err := CheckPath(p); err != nil {
			t.Errorf("CheckPath(%q) = %v, want it accepted", p, err)
		}
	}
}

func TestCheckPathStillReportsEscapesBeforeUnsafeNames(t *testing.T) {
	for _, p := range []string{"/a?.go", `C:\a*.go`, "../a?.go", "a*/../b.go", "a./../b.go", "a /../b.go"} {
		if err := CheckPath(p); err == nil || errors.Is(err, ErrUnsafeName) {
			t.Errorf("CheckPath(%q) = %v, want an unclassified refusal", p, err)
		}
	}
}

func TestCheckPathClassifiesADriveLikePathTheSameEverywhere(t *testing.T) {
	for _, p := range []string{"1:/a.go", `1:\a.go`, "?:/a.go", "é:/a.go", "ab:/a.go", "C:a.go"} {
		if err := CheckPath(p); !errors.Is(err, ErrUnsafeName) {
			t.Errorf("CheckPath(%q) = %v, want ErrUnsafeName", p, err)
		}
	}
	for _, p := range []string{"/x", `\x`, "C:/x", `C:\x`, "z:/x", "//server/share/x", `\\server\share\x`, `\\?\C:\x`, `\\.\pipe\x`, `\??\C:\x`} {
		if err := CheckPath(p); err == nil || !strings.Contains(err.Error(), "is absolute") {
			t.Errorf("CheckPath(%q) = %v, want an absolute path refused", p, err)
		}
	}
}
