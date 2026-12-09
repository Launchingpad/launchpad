package gitlab

import (
	"context"
	"net/http"
	"net/url"
	"strconv"

	"devops/internal/gitapi"
	"devops/internal/scm"
)

var _ scm.DiffReader = (*Client)(nil)

// A small page keeps one answer well under scm.MaxDiffPageBody; the page count
// reaches the 300 files of scm.MaxDiffFiles.
const (
	diffPerPage = 30
	diffPages   = scm.MaxDiffFiles / diffPerPage
)

type diffJSON struct {
	OldPath     string `json:"old_path"`
	NewPath     string `json:"new_path"`
	Diff        string `json:"diff"`
	NewFile     bool   `json:"new_file"`
	RenamedFile bool   `json:"renamed_file"`
	DeletedFile bool   `json:"deleted_file"`
	Collapsed   bool   `json:"collapsed"`
	TooLarge    bool   `json:"too_large"`
}

// ReadDiff lists the diffs of a merge request (GET /merge_requests/{iid}/diffs,
// GitLab 15.7 and later). GitLab sends hunks only, no counts: the counts come
// from the patch. A collapsed or too large file, and a binary one, has no
// patch.
func (c *Client) ReadDiff(ctx context.Context, repo scm.RepoRef, number int64) (scm.Diff, error) {
	pid, err := projectID(repo)
	if err != nil || number < 1 {
		return scm.Diff{}, gitapi.ErrBadRepo
	}
	ctx, cancel := gitapi.WithRouteTimeout(ctx)
	defer cancel()
	var files []scm.DiffFile
	more := false
	for page := 1; page <= diffPages; page++ {
		q := url.Values{"per_page": {strconv.Itoa(diffPerPage)}, "page": {strconv.Itoa(page)}}
		resp, err := c.c.DoWith(ctx, http.MethodGet, "/projects/"+pid+"/merge_requests/"+strconv.FormatInt(number, 10)+"/diffs", q, nil,
			gitapi.CallOptions{MaxBody: scm.MaxDiffPageBody})
		if err != nil {
			if gitapi.IsTooBig(err) {
				more = true // one page over the body cap: keep the files read so far
				break
			}
			return scm.Diff{}, err
		}
		var raw []diffJSON
		if err := resp.JSON(&raw); err != nil {
			return scm.Diff{}, err
		}
		for _, d := range raw {
			files = append(files, d.file())
		}
		if resp.Header.Get("X-Next-Page") == "" {
			break
		}
		if page == diffPages {
			more = true
		}
	}
	return scm.FinishDiff(files, more), nil
}

func (d diffJSON) file() scm.DiffFile {
	f := scm.DiffFile{Path: d.NewPath, Status: scm.FileModified}
	switch {
	case d.NewFile:
		f.Status = scm.FileAdded
	case d.DeletedFile:
		f.Status = scm.FileRemoved
		f.Path = d.OldPath
	case d.RenamedFile:
		f.Status = scm.FileRenamed
		if d.OldPath != "" && d.OldPath != d.NewPath {
			o := d.OldPath
			f.OldPath = &o
		}
	}
	if d.Diff != "" && !d.Collapsed && !d.TooLarge {
		p := d.Diff
		f.Patch = &p
		f.Additions, f.Deletions = scm.CountPatch(p)
	}
	return f
}
