package main

import (
	"bytes"
	"context"
	"errors"
	"maps"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"time"
)

var (
	errPick   = errors.New("Select an available destination for at least one link.")
	errVerify = errors.New("The patch didn’t pass verification. No files were changed. Try a smaller selection.")
	errStale  = errors.New("That scan has expired. Scan the repository again to use its latest files.")
)

type repair struct {
	Diff   string `json:"diff"`
	After  tally  `json:"after"`
	Fixed  int    `json:"fixed"`
	Files  int    `json:"files"`
	Saved  int    `json:"saved"`
	Notice string `json:"notice,omitempty"`
}

type edit struct {
	ref  reference
	text string
}

// All byte offsets and all possible replacements come from the scanned
// snapshot. The browser submits only integer choices, never arbitrary edits.
func mend(ctx context.Context, t *tree, report *report, picks []int) (*repair, []memory, error) {
	if report.Rev != t.rev || report.Repo != t.repo {
		return nil, nil, errStale
	}
	before := t.audit()
	if len(picks) != len(report.Items) || len(report.Items) != len(before.holes) {
		return nil, nil, errPick
	}
	edits := map[string][]edit{}
	var keep []memory
	count := 0
	for i, index := range picks {
		if index == -1 {
			continue
		}
		item, r := report.Items[i], before.holes[i]
		if index < 0 || index >= len(item.Options) {
			return nil, nil, errPick
		}
		opt := item.Options[index]
		if r.from != item.File || r.line != item.Line || r.raw != item.Before ||
			t.check(opt.loc()) != "ok" || r.destination(opt.loc()) != opt.Link {
			return nil, nil, errVerify
		}
		edits[r.from] = append(edits[r.from], edit{r, opt.Link})
		count++
		if item.Rememberable && (item.Pick != index || item.Method == "ambiguous") {
			keep = append(keep, memory{item.Label, item.sourceKey(), opt.fingerprint()})
		}
	}
	if count == 0 {
		return nil, nil, errPick
	}

	patched := *t
	patched.docs = maps.Clone(t.docs)
	for file, list := range edits {
		d := t.docs[file]
		last := 0
		var b bytes.Buffer
		for _, change := range list {
			r := change.ref
			if r.start < last || r.stop > len(d.src) || string(d.src[r.start:r.stop]) != r.raw {
				return nil, nil, errVerify
			}
			b.Write(d.src[last:r.start])
			b.WriteString(change.text)
			last = r.stop
		}
		b.Write(d.src[last:])
		next := parseMD(file, b.Bytes())
		if len(next.refs) != len(d.refs) {
			return nil, nil, errVerify
		}
		patched.docs[file] = next
	}
	after := patched.audit()
	if after.Checked != before.Checked || after.Valid != before.Valid+count || after.Skipped != before.Skipped {
		return nil, nil, errVerify
	}
	// A preserved count isn't sufficient. Check every destination, including
	// healthy ones sharing a line with a replacement.
	for f, list := range edits {
		want := map[int]string{}
		for _, e := range list {
			want[e.ref.start] = e.text
		}
		for i, r := range t.docs[f].refs {
			updated := patched.docs[f].refs[i]
			if link, changed := want[r.start]; changed {
				if updated.raw != link || patched.check(updated.to) != "ok" {
					return nil, nil, errVerify
				}
			} else if r.raw != updated.raw || r.to != updated.to {
				return nil, nil, errVerify
			}
		}
	}
	files := slices.Sorted(maps.Keys(edits))
	diff, err := roundTrip(ctx, t, &patched, files)
	if err != nil {
		return nil, nil, errVerify
	}
	return &repair{Diff: string(diff), Fixed: count, After: after, Files: len(files)}, keep, nil
}

// Only the changed Markdown files enter disposable directories. There is no
// checkout, .git directory, hook, build step, or repository-supplied command.
func roundTrip(ctx context.Context, old, next *tree, files []string) ([]byte, error) {
	tmp, err := os.MkdirTemp("", "darn-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmp)
	root, err := os.OpenRoot(tmp)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	for _, f := range files {
		if !safeName(f) || !isMD(f) {
			return nil, errVerify
		}
		for dir, t := range map[string]*tree{"a": old, "b": next} {
			if err := root.MkdirAll(path.Join(dir, path.Dir(f)), 0700); err != nil {
				return nil, err
			}
			if err := root.WriteFile(path.Join(dir, f), t.docs[f].src, 0600); err != nil {
				return nil, err
			}
		}
	}
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	git := func(dir string, input []byte, args ...string) ([]byte, error) {
		cmd := exec.CommandContext(ctx, "git", args...)
		cmd.Dir = dir
		cmd.Env = []string{"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CEILING_DIRECTORIES=" + filepath.Dir(tmp), "LC_ALL=C", "HOME=" + tmp}
		if input != nil {
			cmd.Stdin = bytes.NewReader(input)
		}
		return cmd.Output()
	}
	diff, err := git(tmp, nil, "-c", "core.quotePath=false", "diff", "--no-index", "--no-prefix", "--no-color", "--no-ext-diff", "--no-textconv", "--", "a", "b")
	var status *exec.ExitError
	if !errors.As(err, &status) || status.ExitCode() != 1 || len(diff) == 0 || len(diff) > 2<<20 {
		return nil, errVerify
	}
	if _, err := git(filepath.Join(tmp, "a"), diff, "apply", "--check", "--apply", "--whitespace=nowarn", "-"); err != nil {
		return nil, err
	}
	for _, f := range files {
		got, err := root.ReadFile("a/" + f)
		if err != nil || !bytes.Equal(got, next.docs[f].src) {
			return nil, errVerify
		}
	}
	return diff, nil
}
