package github

import (
	"context"
	"net/http"
	"net/url"
	"strconv"

	"devops/internal/gitapi"
	"devops/internal/scm"
)

var _ scm.DiffReader = (*Client)(nil)

// diffPerPage and diffPages read at most 300 files (scm.MaxDiffFiles): GitHub
// lists a pull request's files up to 3000. A small page keeps one answer well
// under scm.MaxDiffPageBody even when every file has a large patch.
const (
	diffPerPage = 30
	diffPages   = scm.MaxDiffFiles / diffPerPage
)

type fileJSON struct {
	Filename         string  `json:"filename"`
	PreviousFilename string  `json:"previous_filename"`
	Status           string  `json:"status"`
	Additions        int     `json:"additions"`
	Deletions        int     `json:"deletions"`
	Patch            *string `json:"patch"`
}

// ReadDiff lists the files of a pull request (GET /pulls/{n}/files). GitHub
// leaves "patch" out for a binary file and for one that is too large.
func (c *Client) ReadDiff(ctx context.Context, repo scm.RepoRef, number int64) (scm.Diff, error) {
	if number < 1 {
		return scm.Diff{}, gitapi.ErrBadRepo
	}
	ctx, cancel := gitapi.WithRouteTimeout(ctx)
	defer cancel()
	var files []scm.DiffFile
	more := false
	for page := 1; page <= diffPages; page++ {
		q := url.Values{"per_page": {strconv.Itoa(diffPerPage)}, "page": {strconv.Itoa(page)}}
		resp, err := c.repoCallWith(ctx, repo, http.MethodGet, "/pulls/"+strconv.FormatInt(number, 10)+"/files", q, nil,
			gitapi.CallOptions{MaxBody: scm.MaxDiffPageBody})
		if err != nil {
			if gitapi.IsTooBig(err) {
				// One page over the body cap: keep the files read so far.
				more = true
				break
			}
			return scm.Diff{}, err
		}
		var raw []fileJSON
		if err := resp.JSON(&raw); err != nil {
			return scm.Diff{}, err
		}
		for _, f := range raw {
			files = append(files, f.file())
		}
		if len(raw) < diffPerPage {
			break
		}
		if page == diffPages {
			more = gitapi.NextLink(resp.Header) != ""
		}
	}
	return scm.FinishDiff(files, more), nil
}

func (f fileJSON) file() scm.DiffFile {
	out := scm.DiffFile{Path: f.Filename, Additions: f.Additions, Deletions: f.Deletions, Patch: f.Patch}
	switch f.Status {
	case "added":
		out.Status = scm.FileAdded
	case "removed":
		out.Status = scm.FileRemoved
	case "renamed", "copied":
		out.Status = scm.FileRenamed
		if f.PreviousFilename != "" {
			p := f.PreviousFilename
			out.OldPath = &p
		}
	default:
		out.Status = scm.FileModified
	}
	return out
}
