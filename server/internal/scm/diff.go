package scm

import (
	"context"
	"strings"
)

// The diff of a change request (LAUN-333, decisions-T55). The text is the
// source code of a private repository: it is read on demand, held in memory
// for a short time and never stored, logged or put in an event.
const (
	// MaxDiffFiles is the most files one answer lists; more set Truncated.
	MaxDiffFiles = 300
	// MaxPatchBytes is the longest patch of one file; a longer one has no patch.
	MaxPatchBytes = 1 << 20
	// MaxDiffBytes is the most patch text in one answer; once it is spent the
	// next files have no patch.
	MaxDiffBytes = 5 << 20
	// MaxDiffPageBody is the longest single host answer a diff read accepts.
	MaxDiffPageBody = 6 << 20
)

// The file statuses of a DiffFile.
const (
	FileAdded    = "added"
	FileModified = "modified"
	FileRemoved  = "removed"
	FileRenamed  = "renamed"
)

// DiffFile is one changed file. Patch is the unified diff of the file, hunks
// only (no "diff --git" header); nil when the host sent none (a binary file, a
// file the host left out as too large) or when a cap cut it.
type DiffFile struct {
	Path      string  `json:"path"`
	OldPath   *string `json:"oldPath"` // set for a rename
	Status    string  `json:"status"`
	Additions int     `json:"additions"`
	Deletions int     `json:"deletions"`
	Patch     *string `json:"patch"`
}

// Diff is the changed files of one change request. Truncated is true when a
// cap (files, one patch, all patches) or the host's own limit left something
// out.
type Diff struct {
	Files     []DiffFile `json:"files"`
	Truncated bool       `json:"truncated"`
}

// DiffReader is implemented by an APIClient that can read a change's diff.
type DiffReader interface {
	// ReadDiff returns the diff. The caps of this file apply to what it
	// returns; more is true when the host has more files than it was asked for.
	ReadDiff(ctx context.Context, repo RepoRef, number int64) (Diff, error)
}

// FinishDiff applies the caps. more says the client stopped reading before the
// host's last file.
func FinishDiff(files []DiffFile, more bool) Diff {
	d := Diff{Truncated: more}
	if len(files) > MaxDiffFiles {
		files = files[:MaxDiffFiles]
		d.Truncated = true
	}
	spent := 0
	spentAll := false // once the total is spent, no later patch gets in, small or not
	for i := range files {
		f := files[i]
		if f.Patch != nil {
			p := strings.ToValidUTF8(*f.Patch, "�")
			switch {
			case strings.IndexByte(p, 0) >= 0: // a binary file the host sent as text
				f.Patch = nil
			case spentAll:
				f.Patch = nil
				d.Truncated = true
			case len(p) > MaxPatchBytes:
				f.Patch = nil
				d.Truncated = true
			case spent+len(p) > MaxDiffBytes:
				f.Patch = nil
				d.Truncated = true
				spentAll = true
			default:
				spent += len(p)
				f.Patch = &p
			}
		}
		d.Files = append(d.Files, f)
	}
	if d.Files == nil {
		d.Files = []DiffFile{}
	}
	return d
}

// CountPatch counts the added and removed lines of a patch of hunks. Lines
// before the first "@@" are not counted (a header).
func CountPatch(patch string) (add, del int) {
	in := false
	for _, l := range strings.Split(patch, "\n") {
		if strings.HasPrefix(l, "@@") {
			in = true
			continue
		}
		if !in || l == "" {
			continue
		}
		switch l[0] {
		case '+':
			add++
		case '-':
			del++
		}
	}
	return add, del
}

// SplitGitDiff splits a raw git unified diff into one patch per file, keyed
// in order, each without its header lines (those up to the first "@@"). The
// paths come from the "---" and "+++" lines, else from the "diff --git" line.
// A file with no hunk (binary, a pure rename, a mode change) has an empty
// patch.
func SplitGitDiff(raw string) []RawFilePatch {
	var out []RawFilePatch
	var cur *RawFilePatch
	var body []string
	inHunk := false
	flush := func() {
		if cur != nil {
			cur.Patch = strings.TrimRight(strings.Join(body, "\n"), "\n")
			out = append(out, *cur)
		}
		cur, body, inHunk = nil, nil, false
	}
	for _, l := range strings.Split(raw, "\n") {
		if strings.HasPrefix(l, "diff --git ") {
			flush()
			a, b := splitDiffGitLine(strings.TrimPrefix(l, "diff --git "))
			cur = &RawFilePatch{Old: a, New: b}
			continue
		}
		if cur == nil {
			continue
		}
		if !inHunk {
			switch {
			case strings.HasPrefix(l, "@@"):
				inHunk = true
				body = append(body, l)
			case strings.HasPrefix(l, "--- "):
				cur.Old = trimABPrefix(strings.TrimPrefix(l, "--- "), "a/")
			case strings.HasPrefix(l, "+++ "):
				cur.New = trimABPrefix(strings.TrimPrefix(l, "+++ "), "b/")
			case strings.HasPrefix(l, "rename from "):
				cur.Old = unquoteGitPath(strings.TrimPrefix(l, "rename from "))
			case strings.HasPrefix(l, "rename to "):
				cur.New = unquoteGitPath(strings.TrimPrefix(l, "rename to "))
			case strings.HasPrefix(l, "new file mode"):
				cur.Added = true
			case strings.HasPrefix(l, "deleted file mode"):
				cur.Removed = true
			case strings.HasPrefix(l, "Binary files"), strings.HasPrefix(l, "GIT binary patch"):
				cur.Binary = true
			}
			continue
		}
		body = append(body, l)
	}
	flush()
	return out
}

// RawFilePatch is one file cut out of a raw git diff. Old and New are paths;
// "/dev/null" is "".
type RawFilePatch struct {
	Old, New string
	Added    bool
	Removed  bool
	Binary   bool
	Patch    string
}

func trimABPrefix(s, pre string) string {
	s = strings.TrimRight(s, "\t") // git adds a tab after a path with a space
	if s == "/dev/null" {
		return ""
	}
	return strings.TrimPrefix(unquoteGitPath(s), pre)
}

// unquoteGitPath undoes git's C-style quoting of a path with a special
// character: "\303\244.txt" with its quotes, octal bytes, and \" \\ \n \t and
// the other one-letter escapes. A path with no leading quote is returned as is.
func unquoteGitPath(s string) string {
	s = strings.TrimRight(s, "\t")
	if len(s) < 2 || s[0] != '"' || s[len(s)-1] != '"' {
		return s
	}
	in := s[1 : len(s)-1]
	var b []byte
	for i := 0; i < len(in); i++ {
		c := in[i]
		if c != '\\' || i+1 >= len(in) {
			b = append(b, c)
			continue
		}
		i++
		switch e := in[i]; {
		case e >= '0' && e <= '3' && i+2 < len(in) && in[i+1] >= '0' && in[i+1] <= '7' && in[i+2] >= '0' && in[i+2] <= '7':
			b = append(b, (e-'0')<<6|(in[i+1]-'0')<<3|(in[i+2]-'0'))
			i += 2
		case e == 'a':
			b = append(b, 7)
		case e == 'b':
			b = append(b, 8)
		case e == 'f':
			b = append(b, 12)
		case e == 'n':
			b = append(b, '\n')
		case e == 'r':
			b = append(b, '\r')
		case e == 't':
			b = append(b, '\t')
		case e == 'v':
			b = append(b, 11)
		default:
			b = append(b, e) // \" and \\ (and an unknown escape, kept)
		}
	}
	return string(b)
}

// splitDiffGitLine reads the two paths of a "diff --git" line: quoted
// ("a/x" "b/y"), plain (a/x b/y), or one of each. A plain path with a space is
// cut at " b/"; the "---", "+++" and "rename" lines correct it.
func splitDiffGitLine(s string) (a, b string) {
	s = strings.TrimSpace(s)
	if strings.HasPrefix(s, `"`) {
		end := quotedEnd(s)
		if end < 0 {
			return "", ""
		}
		a = strings.TrimPrefix(unquoteGitPath(s[:end+1]), "a/")
		rest := strings.TrimSpace(s[end+1:])
		return a, strings.TrimPrefix(unquoteGitPath(rest), "b/")
	}
	if i := strings.Index(s, ` "b/`); i > 0 && strings.HasSuffix(s, `"`) {
		return strings.TrimPrefix(s[:i], "a/"), strings.TrimPrefix(unquoteGitPath(s[i+1:]), "b/")
	}
	if i := strings.Index(s, " b/"); i > 0 {
		return strings.TrimPrefix(s[:i], "a/"), s[i+3:]
	}
	return "", ""
}

// quotedEnd is the index of the quote that closes the one at s[0], or -1.
func quotedEnd(s string) int {
	for i := 1; i < len(s); i++ {
		switch s[i] {
		case '\\':
			i++
		case '"':
			return i
		}
	}
	return -1
}
