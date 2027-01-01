package main

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"path"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// The lesson runs against two tiny, real git archives. It works even if
// GitHub rate-limits an anonymous IP. The ZIP comments pin their commits.
//
//go:embed demo/*.zip
var lesson embed.FS

const (
	homeRepo   = "kuma0128/darn-it"
	maxZip     = 24 << 20
	maxFile    = 384 << 10
	maxText    = 5 << 20
	maxDocs    = 400
	maxEntries = 30000
)

var (
	repoRE     = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9-]{0,38}/[a-zA-Z0-9_.-]{1,100}$`)
	commitRE   = regexp.MustCompile(`^[0-9a-f]{40}$`)
	errRepo    = errors.New("Enter a public GitHub repository, like owner/repo.")
	errLarge   = errors.New("That repository is too large for this Sprite. Try a smaller one (up to 24 MiB zipped and 30,000 files).")
	errSource  = errors.New("I couldn’t read that public GitHub snapshot. Check the name and try again.")
	errContent = errors.New("I couldn’t safely read the Markdown in that archive.")
)

var github = &http.Client{Timeout: 18 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error {
	return http.ErrUseLastResponse
}}

func repoName(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	for _, prefix := range []string{"https://github.com/", "github.com/"} {
		if strings.HasPrefix(strings.ToLower(s), prefix) {
			s = s[len(prefix):]
			break
		}
	}
	s = strings.TrimSuffix(strings.TrimSuffix(s, "/"), ".git")
	if !repoRE.MatchString(s) || strings.Trim(path.Base(s), ".") == "" {
		return "", errRepo
	}
	return s, nil
}

func digest(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])
}

type tree struct {
	repo    string
	rev     string
	files   map[string]bool // includes directories, even if they are not Markdown
	docs    map[string]*document
	order   []string
	omitted int
}

func isMD(s string) bool {
	switch strings.ToLower(path.Ext(s)) {
	case ".md", ".markdown", ".mdown", ".mkd":
		return true
	}
	return false
}

// Avoid filesystem aliases and patch header injection. Archive entries never
// become executable files or URLs to fetch. Only regular Markdown is opened.
func safeName(s string) bool {
	if s == "." || !fs.ValidPath(s) || len(s) > 768 || strings.ContainsAny(s, "\\\"") ||
		strings.IndexFunc(s, unicode.IsControl) >= 0 {
		return false
	}
	for part := range strings.SplitSeq(s, "/") {
		if strings.EqualFold(strings.TrimRight(part, " ."), ".git") || strings.Trim(part, " .") == "" {
			return false
		}
	}
	return true
}

func readZip(repo string, blob []byte) (*tree, error) {
	z, err := zip.NewReader(bytes.NewReader(blob), int64(len(blob)))
	if err != nil || !commitRE.MatchString(z.Comment) {
		return nil, errSource
	}
	if len(z.File) > maxEntries {
		return nil, errLarge
	}
	t := &tree{repo: repo, rev: z.Comment, files: make(map[string]bool), docs: make(map[string]*document)}
	entries := make(map[string]*zip.File)
	root := ""
	for _, e := range z.File {
		prefix, f, ok := strings.Cut(e.Name, "/")
		if !ok || prefix == "" {
			return nil, errContent
		}
		if root == "" {
			root = prefix
		}
		if root != prefix {
			return nil, errContent
		}
		f = strings.TrimSuffix(f, "/")
		if f == "" {
			continue
		}
		if !safeName(f) {
			if isMD(f) {
				t.omitted++
			}
			continue
		}
		t.files[f] = true
		for parent := path.Dir(f); parent != "." && !t.files[parent]; parent = path.Dir(parent) {
			t.files[parent] = true
		}
		if !isMD(f) || e.FileInfo().IsDir() {
			continue
		}
		if !e.Mode().IsRegular() || e.UncompressedSize64 > maxFile {
			t.omitted++
			continue
		}
		if entries[f] != nil {
			return nil, errContent
		}
		entries[f] = e
		t.order = append(t.order, f)
	}
	t.files["."] = true
	sort.Slice(t.order, func(i, j int) bool {
		a, b := t.order[i], t.order[j]
		pa, pb := readOrder(a), readOrder(b)
		if pa != pb {
			return pa < pb
		}
		return a < b
	})
	size := 0
	order := t.order[:0]
	for _, f := range t.order {
		e := entries[f]
		if len(order) >= maxDocs || size+int(e.UncompressedSize64) > maxText {
			t.omitted++
			continue
		}
		r, err := e.Open()
		if err != nil {
			return nil, errContent
		}
		body, err := io.ReadAll(io.LimitReader(r, maxFile+1))
		r.Close()
		if err != nil || len(body) > maxFile {
			return nil, errContent
		}
		size += len(body)
		if !utf8.Valid(body) || bytes.IndexByte(body, 0) >= 0 {
			t.omitted++
			continue
		}
		order = append(order, f)
		t.docs[f] = parseMD(f, body)
	}
	t.order = order
	if len(order) == 0 {
		return nil, errors.New("No readable Markdown found here. Try a repository with a README.md.")
	}
	return t, nil
}

func readOrder(f string) int {
	if strings.EqualFold(f, "README.md") {
		return 0
	}
	if !strings.Contains(f, "/") {
		return 1
	}
	if strings.HasPrefix(f, "docs/") {
		return 2
	}
	return 3
}

func getTree(ctx context.Context, repo, ref string) (*tree, error) {
	if !repoRE.MatchString(repo) || ref != "HEAD" && !commitRE.MatchString(ref) {
		return nil, errRepo
	}
	req, err := http.NewRequestWithContext(ctx, "GET", "https://codeload.github.com/"+repo+"/zip/"+ref, nil)
	if err != nil {
		return nil, errSource
	}
	req.Header.Set("User-Agent", "Darn-It-Hackmas")
	res, err := github.Do(req)
	if err != nil {
		return nil, errSource
	}
	defer res.Body.Close()
	switch res.StatusCode {
	case 404:
		return nil, errors.New("GitHub couldn’t find that public repository or revision. Check the name or try the sample.")
	case 403, 429:
		return nil, errors.New("GitHub is limiting requests. The North Pole demo still works.")
	case 200:
	default:
		return nil, errSource
	}
	if res.ContentLength > maxZip {
		return nil, errLarge
	}
	blob, err := io.ReadAll(io.LimitReader(res.Body, maxZip+1))
	if err != nil {
		return nil, errSource
	}
	if len(blob) > maxZip {
		return nil, errLarge
	}
	t, err := readZip(repo, blob)
	if err == nil && ref != "HEAD" && t.rev != ref {
		return nil, errSource
	}
	return t, err
}

func sampleTree(stage string) *tree {
	blob, err := lesson.ReadFile("demo/" + stage + ".zip")
	if err != nil {
		panic(err)
	}
	t, err := readZip(homeRepo, blob)
	if err != nil {
		panic(fmt.Errorf("invalid example %s: %w", stage, err))
	}
	return t
}
