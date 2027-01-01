package main

import (
	"bytes"
	"html"
	"net/url"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/yuin/goldmark/v2/ast"
	"github.com/yuin/goldmark/v2/extension"
	"github.com/yuin/goldmark/v2/parser"
	"github.com/yuin/goldmark/v2/text"
)

// This short excerpt goes to the person reviewing the link. Models see
// public labels, paths and headings only, never the surrounding prose.
func (d *document) excerpt(r reference) string {
	left := d.src[max(0, r.start-180):r.start]
	left = left[bytes.LastIndexByte(left, '\n')+1:]
	right := d.src[r.stop:min(len(d.src), r.stop+110)]
	if end := bytes.IndexByte(right, '\n'); end >= 0 {
		right = right[:end]
	}
	line := strings.ToValidUTF8(string(left)+r.raw+string(right), "")
	line = strings.Replace(line, "["+r.label+"]("+r.raw+")", r.label, 1)
	line = strings.TrimLeft(line, "•-+*0123456789. \t")
	if len(line) <= len(r.label)+2 || len(line) > 270 {
		return ""
	}
	return strings.TrimSpace(line)
}

type document struct {
	name, title, hash string
	src               []byte
	anchors           map[string]string
	heads             []string
	refs              []reference
	skipped           int
}

type location struct{ file, anchor string }

type reference struct {
	from, raw, label  string
	start, stop, line int
	root              bool
	query             string
	to                location
}

func short(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

func plain(n ast.Node, src []byte) string {
	var b strings.Builder
	_ = ast.Walk(n, func(child ast.Node, entering bool) (ast.WalkStatus, error) {
		if entering {
			switch v := child.(type) {
			case *ast.Text:
				b.WriteString(v.Value.Value(src))
				if v.SoftLineBreak() || v.HardLineBreak() {
					b.WriteByte(' ')
				}
			case *ast.CodeSpan:
				b.WriteString(v.Value.Value(src))
			case *ast.AutoLink:
				b.WriteString(v.Label.Value(src))
			}
		}
		return ast.WalkContinue, nil
	})
	return strings.TrimSpace(b.String())
}

// GitHub-style heading anchors keep repeated spaces and number collisions
// across the whole document, including headings that already end in "-1".
func slug(s string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r == ' ':
			return '-'
		case r == '-' || r == '_' || unicode.IsMark(r) || unicode.IsNumber(r) || unicode.IsLetter(r):
			return unicode.ToLower(r)
		}
		return -1
	}, s)
}

var htmlID = regexp.MustCompile(`(?i)<[a-z][^<>]*?\s(?:id|name)\s*=\s*(?:"([^"]+)"|'([^']+)'|([^\s>]+))`)

func (d *document) readAnchors(s string) {
	for _, m := range htmlID.FindAllStringSubmatch(s, -1) {
		id := html.UnescapeString(m[1] + m[2] + m[3])
		d.anchors[id] = id
	}
}

func parseMD(name string, src []byte) *document {
	d := &document{name: name, src: src, hash: digest(string(src)), anchors: make(map[string]string)}
	doc := parser.New(parser.WithExtensions(extension.NewGFMParser())).Parse(src)
	seen := map[int]bool{}
	numbers := map[string]int{}
	var breaks []int
	for i, c := range src {
		if c == '\n' {
			breaks = append(breaks, i)
		}
	}
	// The AST gives us the byte range of the destination itself. A reference
	// definition used ten times is one edit; prose and code stay untouched.
	add := func(n ast.Node, dest text.SingleLineValue) {
		if dest.IsOwned() || dest.IsEmpty() {
			return
		}
		pos := dest.Index()
		if seen[pos.Start] {
			return
		}
		seen[pos.Start] = true
		r := reference{from: name, raw: dest.Str(src), start: pos.Start, stop: pos.Stop, line: sort.SearchInts(breaks, pos.Start) + 1}
		if !r.resolve(dest.Value(src)) {
			d.skipped++
			return
		}
		r.label = short(strings.Join(strings.Fields(plain(n, src)), " "), 180)
		if r.label == "" {
			r.label = short(r.raw, 100)
		}
		d.refs = append(d.refs, r)
	}
	_ = ast.Walk(doc, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		switch v := n.(type) {
		case *ast.Heading:
			title := plain(n, src)
			if d.title == "" {
				d.title = short(title, 200)
			}
			base := slug(title)
			id := base
			for {
				if _, exists := numbers[id]; !exists {
					break
				}
				numbers[base]++
				id = base + "-" + strconv.Itoa(numbers[base])
			}
			numbers[id] = 0
			if id != "" {
				d.anchors[id] = short(title, 200)
				d.heads = append(d.heads, id)
			}
		case *ast.RawHTML:
			d.readAnchors(v.Value.Str(src))
		case *ast.HTMLBlock:
			d.readAnchors(v.Value.Str(src))
		case *ast.Link:
			add(v, v.Destination)
		case *ast.Image:
			add(v, v.Destination)
		}
		return ast.WalkContinue, nil
	})
	sort.Slice(d.refs, func(i, j int) bool { return d.refs[i].start < d.refs[j].start })
	if d.title == "" {
		d.title = path.Base(name)
	}
	return d
}

func (r *reference) resolve(dest string) bool {
	if len(dest) > 1600 || strings.HasPrefix(dest, "//") || strings.ContainsAny(dest, "\r\n\\") {
		return false
	}
	u, err := url.Parse(dest)
	if err != nil || u.IsAbs() || u.Host != "" || u.User != nil || u.Opaque != "" ||
		!utf8.ValidString(u.Path) || !utf8.ValidString(u.Fragment) {
		return false
	}
	r.root = strings.HasPrefix(u.Path, "/")
	r.to = location{file: r.from, anchor: u.Fragment}
	if u.Path != "" {
		if r.root {
			r.to.file = strings.TrimPrefix(path.Clean(u.Path), "/")
			if r.to.file == "" {
				r.to.file = "."
			}
		} else {
			r.to.file = path.Join(path.Dir(r.from), u.Path)
		}
	}
	if r.to.file != "." && !safeName(r.to.file) {
		return false
	}
	if u.RawQuery != "" || u.ForceQuery {
		r.query = "?" + u.RawQuery
	}
	return r.to.file != r.from || u.Fragment != "" || u.Path != ""
}

func escapePart(s string) string {
	x := url.PathEscape(s)
	// Parentheses, colons and ampersands can change Markdown parsing.
	return strings.NewReplacer("(", "%28", ")", "%29", ":", "%3A", "&", "%26").Replace(x)
}

func (r reference) destination(to location) string {
	var file string
	if to.file != r.from || r.root || to.anchor == "" {
		file = to.file
		if !r.root {
			file, _ = filepath.Rel(path.Dir(r.from), to.file)
		}
		parts := strings.Split(file, "/")
		for i, p := range parts {
			parts[i] = escapePart(p)
		}
		file = strings.Join(parts, "/")
		if r.root {
			file = "/" + file
		}
	}
	file += r.query
	if to.anchor != "" {
		file += "#" + escapePart(to.anchor)
	}
	return file
}

// Distinguish a broken link from something we cannot verify, such as
// an anchor inside an oversized document or a line in a non-Markdown file.
func (t *tree) check(l location) string {
	if !t.files[l.file] {
		return "file"
	}
	if l.anchor == "" {
		return "ok"
	}
	d := t.docs[l.file]
	if d == nil {
		return "unknown"
	}
	if _, ok := d.anchors[l.anchor]; ok {
		return "ok"
	}
	return "section"
}

func (t *tree) audit() tally {
	result := tally{Docs: len(t.order), Omitted: t.omitted}
	for _, name := range t.order {
		d := t.docs[name]
		result.Skipped += d.skipped
		for _, r := range d.refs {
			switch t.check(r.to) {
			case "ok":
				result.Valid++
			case "unknown":
				result.Skipped++
			default:
				result.Broken++
				if len(result.holes) < maxHoles {
					result.holes = append(result.holes, r)
				}
			}
		}
	}
	result.Checked = result.Valid + result.Broken
	return result
}

type tally struct {
	Docs    int `json:"docs"`
	Checked int `json:"checked"`
	Valid   int `json:"valid"`
	Broken  int `json:"broken"`
	Skipped int `json:"skipped"`
	Omitted int `json:"omitted"`
	holes   []reference
}
