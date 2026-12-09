package bitbucket

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"
	"strings"

	"devops/internal/gitapi"
	"devops/internal/scm"
)

var _ scm.DiffReader = (*Client)(nil)

const diffPages = 3 // 300 files at 100 a page (scm.MaxDiffFiles)

// ReadDiff reads the diff of a pull request. Cloud: /diffstat for the file
// list and counts, /diff (a raw unified diff, cut into files) for the
// patches. Data Center: /diff, which sends the hunks as JSON; they are written
// back as unified text. A diff the host sends larger than scm.MaxDiffPageBody
// gives the Cloud file list with no patches, and on Data Center an empty,
// truncated answer.
func (c *Client) ReadDiff(ctx context.Context, repo scm.RepoRef, number int64) (scm.Diff, error) {
	call := c.callForWith(repo)
	if call == nil || number < 1 {
		return scm.Diff{}, gitapi.ErrBadRepo
	}
	ctx, cancel := gitapi.WithRouteTimeout(ctx)
	defer cancel()
	if c.cloud {
		return c.cloudDiff(ctx, call, number)
	}
	return c.dcDiff(ctx, call, number)
}

type statEntry struct {
	Status       string `json:"status"`
	LinesAdded   int    `json:"lines_added"`
	LinesRemoved int    `json:"lines_removed"`
	Old          *struct {
		Path string `json:"path"`
	} `json:"old"`
	New *struct {
		Path string `json:"path"`
	} `json:"new"`
}

func (c *Client) cloudDiff(ctx context.Context, call callOptFn, number int64) (scm.Diff, error) {
	id := strconv.FormatInt(number, 10)
	var stats []statEntry
	more := false
	param := ""
	for p := 1; p <= diffPages; p++ {
		q := url.Values{"pagelen": {"100"}}
		if param != "" {
			q.Set("page", param)
		}
		resp, err := call(ctx, "GET", "/pullrequests/"+id+"/diffstat", q, nil, gitapi.CallOptions{MaxBody: scm.MaxDiffPageBody})
		if err != nil {
			return scm.Diff{}, err
		}
		lp, err := c.page(resp)
		if err != nil {
			return scm.Diff{}, err
		}
		for _, raw := range lp.Values {
			var e statEntry
			if json.Unmarshal(raw, &e) == nil {
				stats = append(stats, e)
			}
		}
		var next bool
		if param, next, err = c.nextParam(lp); err != nil {
			return scm.Diff{}, err
		}
		if !next {
			break
		}
		if p == diffPages {
			more = true
		}
	}
	// The raw diff. Cloud redirects it to the repository diff (same origin).
	patches := map[string]string{}
	noPatches := false
	if len(stats) > 0 {
		resp, err := call(ctx, "GET", "/pullrequests/"+id+"/diff", nil, nil,
			gitapi.CallOptions{MaxBody: scm.MaxDiffPageBody, Accept: "text/plain", FollowSameOrigin: true})
		switch {
		case err == nil:
			for _, f := range scm.SplitGitDiff(string(resp.Body)) {
				if f.Patch != "" {
					key := f.New
					if key == "" {
						key = f.Old
					}
					patches[key] = f.Patch
				}
			}
		case gitapi.IsTooBig(err):
			noPatches = true
		default:
			return scm.Diff{}, err
		}
	}
	files := make([]scm.DiffFile, 0, len(stats))
	for _, e := range stats {
		f := scm.DiffFile{Additions: e.LinesAdded, Deletions: e.LinesRemoved, Status: scm.FileModified}
		oldp, newp := "", ""
		if e.Old != nil {
			oldp = e.Old.Path
		}
		if e.New != nil {
			newp = e.New.Path
		}
		f.Path = newp
		switch e.Status {
		case "added":
			f.Status = scm.FileAdded
		case "removed":
			f.Status = scm.FileRemoved
			f.Path = oldp
		case "renamed":
			f.Status = scm.FileRenamed
			if oldp != "" && oldp != newp {
				o := oldp
				f.OldPath = &o
			}
		}
		if p, ok := patches[f.Path]; ok {
			f.Patch = &p
		}
		files = append(files, f)
	}
	d := scm.FinishDiff(files, more)
	if noPatches {
		d.Truncated = true
	}
	return d, nil
}

type dcDiffJSON struct {
	Diffs []struct {
		Source      *dcPath `json:"source"`
		Destination *dcPath `json:"destination"`
		Hunks       []struct {
			SourceLine      int `json:"sourceLine"`
			SourceSpan      int `json:"sourceSpan"`
			DestinationLine int `json:"destinationLine"`
			DestinationSpan int `json:"destinationSpan"`
			Segments        []struct {
				Type  string `json:"type"`
				Lines []struct {
					Line string `json:"line"`
				} `json:"lines"`
			} `json:"segments"`
		} `json:"hunks"`
		Truncated bool `json:"truncated"`
	} `json:"diffs"`
	Truncated bool `json:"truncated"`
}

type dcPath struct {
	ToString string `json:"toString"`
}

func (c *Client) dcDiff(ctx context.Context, call callOptFn, number int64) (scm.Diff, error) {
	q := url.Values{"contextLines": {"3"}, "whitespace": {"show"}}
	resp, err := call(ctx, "GET", "/pull-requests/"+strconv.FormatInt(number, 10)+"/diff", q, nil, gitapi.CallOptions{MaxBody: scm.MaxDiffPageBody})
	if err != nil {
		if gitapi.IsTooBig(err) {
			return scm.Diff{Files: []scm.DiffFile{}, Truncated: true}, nil
		}
		return scm.Diff{}, err
	}
	var raw dcDiffJSON
	if err := resp.JSON(&raw); err != nil {
		return scm.Diff{}, err
	}
	trunc := raw.Truncated
	files := make([]scm.DiffFile, 0, len(raw.Diffs))
	for _, d := range raw.Diffs {
		f := scm.DiffFile{Status: scm.FileModified}
		src, dst := "", ""
		if d.Source != nil {
			src = d.Source.ToString
		}
		if d.Destination != nil {
			dst = d.Destination.ToString
		}
		f.Path = dst
		switch {
		case d.Source == nil:
			f.Status = scm.FileAdded
		case d.Destination == nil:
			f.Status = scm.FileRemoved
			f.Path = src
		case src != dst:
			f.Status = scm.FileRenamed
			o := src
			f.OldPath = &o
		}
		if len(d.Hunks) > 0 {
			var b strings.Builder
			for _, h := range d.Hunks {
				fmt.Fprintf(&b, "@@ -%d,%d +%d,%d @@\n", h.SourceLine, h.SourceSpan, h.DestinationLine, h.DestinationSpan)
				for _, sg := range h.Segments {
					pre := " "
					switch sg.Type {
					case "ADDED":
						pre = "+"
					case "REMOVED":
						pre = "-"
					}
					for _, l := range sg.Lines {
						b.WriteString(pre + l.Line + "\n")
					}
				}
			}
			p := b.String()
			f.Patch = &p
			f.Additions, f.Deletions = scm.CountPatch(p)
		}
		if d.Truncated {
			trunc = true
		}
		files = append(files, f)
	}
	out := scm.FinishDiff(files, trunc)
	return out, nil
}
