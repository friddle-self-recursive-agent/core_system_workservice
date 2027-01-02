package onedev

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"
)

type Revision struct {
	Hash    string   `json:"hash"`
	Date    string   `json:"date"`
	Subject string   `json:"subject"`
	Body    string   `json:"body,omitempty"`
	Files   []string `json:"files,omitempty"`
}

// History pins the query to the head returned by this project's verified
// default branch. No arbitrary revision, path or query language is exposed.
func (p *Projects) History(ctx context.Context, id int, repository string, count int) (string, []Revision, error) {
	if count < 1 || count > 10 {
		return "", nil, errors.New("invalid revision count")
	}
	if err := p.Verify(ctx, id, repository); err != nil {
		return "", nil, err
	}
	branch, head, err := p.Head(ctx, id)
	if err != nil {
		return "", nil, err
	}
	var rows []struct {
		Hash, CommitDate, Subject, Body string
		FileChanges                     []struct{ OldPath, NewPath string }
	}
	path := fmt.Sprintf("repositories/%d/commits?count=%d&query=%s&field=SUBJECT&field=BODY&field=COMMIT_DATE&field=FILE_CHANGES", id, count, url.QueryEscape("until commit("+head+")"))
	if err = p.get(ctx, path, &rows); err != nil {
		return "", nil, err
	}
	if len(rows) == 0 || len(rows) > count || rows[0].Hash != head {
		return "", nil, errors.New("commit history did not match HEAD")
	}
	out := make([]Revision, 0, len(rows))
	clean := func(s string, n int) string {
		if strings.Contains(s, p.secret) {
			return "[redacted]"
		}
		chars := []rune(strings.Join(strings.Fields(s), " "))
		return string(chars[:min(n, len(chars))])
	}
	for _, r := range rows {
		if !hashPattern.MatchString(r.Hash) || len(r.CommitDate) < 10 {
			return "", nil, errors.New("invalid commit record")
		}
		v := Revision{Hash: r.Hash, Date: clean(r.CommitDate, 32), Subject: clean(r.Subject, 180), Body: clean(r.Body, 450)}
		for _, f := range r.FileChanges[:min(len(r.FileChanges), 5)] {
			name := f.NewPath
			if name == "" {
				name = f.OldPath
			}
			if name != "" {
				v.Files = append(v.Files, clean(name, 100))
			}
		}
		out = append(out, v)
	}
	return branch, out, nil
}
