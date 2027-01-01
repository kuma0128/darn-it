package main

import (
	"context"
	"fmt"
	"path"
	"sort"
	"strings"
	"unicode"
)

const maxHoles = 32

type candidate struct {
	Path       string  `json:"path"`
	Anchor     string  `json:"anchor,omitempty"`
	Title      string  `json:"title"`
	Link       string  `json:"link"`
	Score      float64 `json:"score,omitempty"`
	Similarity float64 `json:"similarity,omitempty"`
}

func (c candidate) loc() location       { return location{c.Path, c.Anchor} }
func (c candidate) fingerprint() string { return digest(c.Path + "\x00" + c.Anchor) }

type hole struct {
	File         string      `json:"file"`
	Line         int         `json:"line"`
	Before       string      `json:"before"`
	Label        string      `json:"label"`
	Context      string      `json:"context,omitempty"`
	Kind         string      `json:"kind"`
	Method       string      `json:"method"`
	Why          string      `json:"why"`
	Options      []candidate `json:"options"`
	Pick         int         `json:"pick"` // -1: the agent needs a decision
	Rememberable bool        `json:"rememberable"`
}

type report struct {
	ID        string   `json:"id"`
	Repo      string   `json:"repo"`
	Rev       string   `json:"rev"`
	Base      string   `json:"base,omitempty"`
	Demo      bool     `json:"demo"`
	Tally     tally    `json:"tally"`
	Items     []hole   `json:"items"`
	Embedded  int      `json:"embedded"`
	Ranked    int      `json:"ranked"`
	Cached    int      `json:"cached"`
	Recalled  int      `json:"recalled"`
	HasMemory bool     `json:"hasMemory"`
	Connected bool     `json:"connected"`
	Notice    []string `json:"notice,omitempty"`
}

type agent struct {
	t     *tree
	old   *tree
	pc    *needle
	scope string
	out   *report
	emit  func(string)
	calls int
}

func (a *agent) inspect(ctx context.Context) *report {
	t := a.t
	a.out = &report{Repo: t.repo, Rev: t.rev, Tally: t.audit(), Items: []hole{}, HasMemory: a.scope != "", Connected: a.pc != nil}
	if a.old != nil {
		a.out.Base = a.old.rev
	}
	tally := a.out.Tally
	a.emit(fmt.Sprintf("Checked %d local links across %d Markdown files.", tally.Checked, tally.Docs))
	if tally.Broken > maxHoles {
		a.out.Notice = append(a.out.Notice, "Showing the first 32 broken links. Apply the patch and rescan for the rest.")
	}
	if a.old != nil && tally.Broken > 0 {
		a.emit("Comparing file contents with the earlier revision.")
	}
	for _, r := range tally.holes {
		h := hole{File: r.from, Line: r.line, Before: r.raw, Label: r.label,
			Kind: t.check(r.to), Pick: -1, Options: []candidate{}}
		if !a.trace(r, &h) {
			a.find(ctx, r, &h)
		}
		if h.Method == "ambiguous" || h.Method == "review" {
			h.Context = t.docs[r.from].excerpt(r)
		}
		a.out.Items = append(a.out.Items, h)
	}
	return a.out
}

func (a *agent) option(r reference, to location) candidate {
	title := path.Base(to.file)
	if doc := a.t.docs[to.file]; doc != nil {
		title = doc.title
		if to.anchor != "" {
			title = doc.anchors[to.anchor]
		}
	}
	return candidate{Path: to.file, Anchor: to.anchor, Title: title, Link: r.destination(to)}
}

func (a *agent) trace(r reference, h *hole) bool {
	accept := func(to location, method, why string) bool {
		h.Method = method
		h.Why = why
		h.Options = []candidate{a.option(r, to)}
		h.Pick = 0
		return true
	}
	if h.Kind == "section" {
		normalized := slug(r.to.anchor)
		doc := a.t.docs[r.to.file]
		if _, found := doc.anchors[normalized]; normalized != "" && found {
			return accept(location{r.to.file, normalized}, "anchor", "The section still exists. Its heading uses GitHub’s lowercase, punctuation-free anchor.")
		}
		return false
	}
	// A unique byte-for-byte match at a different path beats a similar name.
	if a.old != nil {
		if doc := a.old.docs[r.to.file]; doc != nil && len(doc.src) > 0 {
			var moves []location
			for _, f := range a.t.order {
				to := location{f, r.to.anchor}
				if a.t.docs[f].hash == doc.hash && a.t.check(to) == "ok" {
					moves = append(moves, to)
				}
			}
			if len(moves) == 1 {
				return accept(moves[0], "moved", "One file is byte-for-byte identical to the previous target. Its path changed.")
			}
		}
	}
	var sameCase, leaves []location
	for f := range a.t.files {
		if !strings.EqualFold(path.Base(f), path.Base(r.to.file)) {
			continue
		}
		to := location{f, r.to.anchor}
		if a.t.check(to) != "ok" {
			continue
		}
		if strings.EqualFold(f, r.to.file) {
			sameCase = append(sameCase, to)
		}
		leaves = append(leaves, to)
	}
	if len(sameCase) == 1 {
		return accept(sameCase[0], "case", "This path exists with different capitalization. GitHub paths are case sensitive.")
	}
	if len(leaves) == 1 {
		return accept(leaves[0], "filename", "Only one path has the same filename. Check that it still means the same thing.")
	}
	if len(leaves) > 1 {
		sort.Slice(leaves, func(i, j int) bool { return leaves[i].file < leaves[j].file })
		for _, to := range leaves[:min(len(leaves), 6)] {
			h.Options = append(h.Options, a.option(r, to))
		}
		h.Method = "ambiguous"
		h.Why = "Two files share this name. Which one fits the sentence?"
		if len(leaves) > 2 {
			h.Why = fmt.Sprintf("%d files share this name. You pick the destination. Showing up to six paths.", len(leaves))
		}
		// A previous explicit choice is the only reason to break this tie.
		return false
	}
	return false
}

func terms(s string) []string {
	return strings.FieldsFunc(strings.ToLower(s), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsNumber(r) })
}

func (a *agent) pool(r reference) []candidate {
	var opts []candidate
	if d := a.t.docs[r.to.file]; d != nil {
		for _, id := range d.heads {
			if len(id) < 500 {
				opts = append(opts, a.option(r, location{d.name, id}))
			}
		}
	} else if isMD(r.to.file) {
		for _, f := range a.t.order {
			if f == r.from {
				continue
			}
			d := a.t.docs[f]
			if r.to.anchor == "" {
				opts = append(opts, a.option(r, location{file: f}))
			} else if _, ok := d.anchors[r.to.anchor]; ok {
				opts = append(opts, a.option(r, location{f, r.to.anchor}))
			}
		}
	}
	// Limit paid work before contacting the connector. Exact terms and
	// neighboring paths help trim a very large table of contents.
	query := map[string]bool{}
	for _, s := range terms(r.label + " " + path.Base(r.to.file) + " " + r.to.anchor) {
		query[s] = true
	}
	for i, c := range opts {
		for _, s := range terms(c.Title + " " + path.Base(c.Path)) {
			if query[s] {
				opts[i].Similarity++
			}
		}
		if path.Dir(r.to.file) == path.Dir(c.Path) {
			opts[i].Similarity += 0.1
		}
	}
	sort.SliceStable(opts, func(i, j int) bool { return opts[i].Similarity > opts[j].Similarity })
	opts = opts[:min(64, len(opts))]
	for i := range opts {
		opts[i].Similarity = 0
	}
	return opts
}

func (a *agent) loseAI() {
	if a.pc != nil {
		a.out.Notice = append(a.out.Notice, "Pinecone didn’t respond. Path checks still work. Review any unranked choices.")
		a.pc = nil
		a.out.Connected = false
	}
}

func (a *agent) find(ctx context.Context, r reference, h *hole) {
	tie := h.Method == "ambiguous"
	opts := h.Options
	if !tie {
		opts = a.pool(r)
		h.Method = "review"
		h.Why = "No reliable match. Choose only if a destination looks right."
		h.Options = opts[:min(4, len(opts))]
	}
	if len(opts) == 0 {
		h.Method = "unresolved"
		h.Why = "I can’t prove a replacement in this snapshot. I’ll leave the link untouched."
		return
	}
	if a.pc == nil || a.calls >= 5 || ctx.Err() != nil {
		return
	}
	h.Rememberable = true
	if tie && a.scope == "" {
		return
	}
	a.calls++
	if a.calls == 1 {
		a.emit("Looking up likely destinations through the Pinecone connector.")
	}
	words := h.Label
	q, err := a.pc.embed(ctx, []string{words}, "query")
	if err != nil {
		a.loseAI()
		return
	}
	a.out.Embedded++
	if a.scope != "" {
		pick, err := a.pc.recall(ctx, a.scope, h.sourceKey(), q[0])
		if err == nil && pick != "" {
			for i, c := range opts {
				if c.fingerprint() == pick {
					h.Options = append([]candidate{c}, opts[:min(3, i)]...)
					for _, other := range opts[i+1:] {
						if len(h.Options) < 4 {
							h.Options = append(h.Options, other)
						}
					}
					h.Pick = 0
					h.Method = "memory"
					h.Why = "You chose this destination for a matching link before. It still resolves in this snapshot."
					a.out.Recalled++
					return
				}
			}
		}
		if err != nil {
			a.out.Notice = append(a.out.Notice, "Couldn’t read saved preferences for this link.")
		}
	}
	if tie {
		return
	}
	topics := make([]string, len(opts))
	for i, o := range opts {
		topics[i] = o.Title
		if o.Anchor == "" {
			topics[i] += " — " + o.Path
		}
	}
	ranks, cached, err := a.pc.rank(ctx, words, topics, q[0])
	if err != nil {
		a.loseAI()
		return
	}
	if cached {
		a.out.Cached++
	} else {
		a.out.Ranked++
	}
	h.Options = []candidate{}
	for _, v := range ranks[:min(len(ranks), 4)] {
		c := opts[v.Index]
		c.Score = v.Score
		c.Similarity = v.Similarity
		h.Options = append(h.Options, c)
	}
	if len(ranks) > 0 && ranks[0].Score >= 0.60 && (len(ranks) == 1 || ranks[0].Score-ranks[1].Score >= 0.18) {
		h.Method = "semantic"
		h.Pick = 0
		h.Why = "Pinecone found a close match in meaning. The destination resolves."
		// Expose the change in ordering when the cross-encoder corrects
		// the nearest neighbor. A relevance score is not a probability.
		nearest := ranks[0]
		for _, other := range ranks[1:] {
			if other.Similarity > nearest.Similarity {
				nearest = other
			}
		}
		if nearest.Index != ranks[0].Index {
			h.Why = fmt.Sprintf("Vector search favored “%s”. Pinecone’s reranker moved “%s” ahead. The new destination resolves.", opts[nearest.Index].Title, h.Options[0].Title)
		}
	} else {
		h.Why = "Pinecone ranked these destinations, but there’s no clear winner. I won’t pick one for you."
	}
}

func (h hole) sourceKey() string { return digest(h.File + "\n" + h.Before) }
