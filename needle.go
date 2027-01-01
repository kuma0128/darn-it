package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

const (
	directoryURL = "http://sprite.internal/v1/gateway/list"
	memoryPath   = "indexes/darn-it/namespaces/repairs/documents/"
	pineVersion  = "2026-10"
)

var errNeedle = errors.New("Pinecone is unavailable")

// The server gets a gateway URL, never a provider key. This is the only
// client allowed to speak to the Sprite's internal gateway.
type needle struct {
	client *http.Client
	base   string
	dir    string
}

func openNeedle(dir string) *needle {
	return &needle{dir: dir, client: &http.Client{
		Timeout:       7 * time.Second,
		Transport:     &http.Transport{MaxIdleConnsPerHost: 4, IdleConnTimeout: 25 * time.Second},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

func (p *needle) connect(ctx context.Context) error {
	if p.base != "" {
		return nil
	}
	req, _ := http.NewRequestWithContext(ctx, "GET", directoryURL, nil)
	res, err := p.client.Do(req)
	if err != nil {
		return errNeedle
	}
	defer res.Body.Close()
	var listing struct {
		Connections []struct {
			Provider string `json:"provider"`
			URL      string `json:"gateway_base_url"`
		} `json:"connections"`
	}
	if res.StatusCode != 200 || json.NewDecoder(io.LimitReader(res.Body, 2<<20)).Decode(&listing) != nil {
		return errNeedle
	}
	for _, c := range listing.Connections {
		u, err := url.Parse(c.URL)
		if c.Provider == "pinecone" && err == nil && u.Scheme == "http" && u.Host == "sprite.internal" &&
			u.User == nil && u.RawQuery == "" && u.Fragment == "" && strings.HasPrefix(u.Path, "/v1/gateway/pinecone/") {
			p.base = strings.TrimRight(c.URL, "/") + "/"
			return nil
		}
	}
	return errNeedle
}

func (p *needle) post(ctx context.Context, route string, body, out any) error {
	if err := p.connect(ctx); err != nil {
		return err
	}
	buf, err := json.Marshal(body)
	if err != nil {
		return errNeedle
	}
	req, err := http.NewRequestWithContext(ctx, "POST", p.base+route, bytes.NewReader(buf))
	if err != nil {
		return errNeedle
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Pinecone-Api-Version", pineVersion)
	res, err := p.client.Do(req)
	if err != nil {
		return errNeedle
	}
	defer res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		if res.StatusCode == 401 || res.StatusCode == 403 {
			p.base = ""
		}
		return errNeedle
	}
	if out != nil && json.NewDecoder(io.LimitReader(res.Body, 4<<20)).Decode(out) != nil {
		return errNeedle
	}
	return nil
}

type object = map[string]any
type embedding []float32

func (p *needle) embed(ctx context.Context, texts []string, kind string) ([]embedding, error) {
	in := make([]object, len(texts))
	for i, s := range texts {
		in[i] = object{"text": s}
	}
	var out struct{ Data []struct{ Values embedding } }
	err := p.post(ctx, "embed", object{"model": "multilingual-e5-large", "inputs": in,
		"parameters": object{"input_type": kind, "truncate": "END"}}, &out)
	if err != nil || len(out.Data) != len(texts) {
		return nil, errNeedle
	}
	vectors := make([]embedding, len(texts))
	for i, r := range out.Data {
		if len(r.Values) != 1024 {
			return nil, errNeedle
		}
		vectors[i] = r.Values
	}
	return vectors, nil
}

func cosine(a, b embedding) float64 {
	var ab, aa, bb float64
	for i, x := range a {
		ab += float64(x * b[i])
		aa += float64(x * x)
		bb += float64(b[i] * b[i])
	}
	if aa == 0 || bb == 0 {
		return 0
	}
	return ab / math.Sqrt(aa*bb)
}

type rank struct {
	Index      int     `json:"index"`
	Score      float64 `json:"score"`
	Similarity float64 `json:"similarity"`
}

// Search only the candidates that survived the path/fragment checks. The
// expensive rerank result is shared for identical, public inputs. No browser
// choices enter this cache.
func (p *needle) rank(ctx context.Context, query string, topics []string, q embedding) ([]rank, bool, error) {
	request, _ := json.Marshal([]any{pineVersion, "e5/bge-v2-m3", query, topics})
	cache := filepath.Join(p.dir, "rank-"+digest(string(request))+".json")
	var ranks []rank
	if b, e := os.ReadFile(cache); e == nil && json.Unmarshal(b, &ranks) == nil && validRanks(ranks, len(topics)) {
		return ranks, true, nil
	}
	vecs, err := p.embed(ctx, topics, "passage")
	if err != nil {
		return nil, false, err
	}
	ranks = make([]rank, len(topics))
	for i, v := range vecs {
		ranks[i] = rank{Index: i, Similarity: cosine(q, v)}
	}
	sort.SliceStable(ranks, func(i, j int) bool { return ranks[i].Similarity > ranks[j].Similarity })
	ranks = ranks[:min(8, len(ranks))]
	docs := make([]object, len(ranks))
	for i, r := range ranks {
		docs[i] = object{"text": topics[r.Index]}
	}
	var out struct{ Data []rank }
	err = p.post(ctx, "rerank", object{"model": "bge-reranker-v2-m3", "query": query,
		"documents": docs, "top_n": len(docs), "return_documents": false}, &out)
	if err != nil || !validRanks(out.Data, len(ranks)) {
		return nil, false, errNeedle
	}
	for _, r := range out.Data {
		ranks[r.Index].Score = r.Score
	}
	sort.SliceStable(ranks, func(i, j int) bool { return ranks[i].Score > ranks[j].Score })
	if b, err := json.Marshal(ranks); err == nil {
		_ = os.WriteFile(cache, b, 0600)
	}
	return ranks, false, nil
}

func validRanks(ranks []rank, candidates int) bool {
	if len(ranks) == 0 || len(ranks) != min(candidates, 8) {
		return false
	}
	seen := make(map[int]bool)
	for _, r := range ranks {
		if r.Index < 0 || r.Index >= candidates || seen[r.Index] || r.Score < 0 || r.Score > 1 {
			return false
		}
		seen[r.Index] = true
	}
	return true
}

// Only vectors of public link labels and opaque digests go into the index.
// A memory can select an existing candidate. It cannot invent a destination.
func (p *needle) recall(ctx context.Context, scope, source string, query embedding) (string, error) {
	var result struct {
		Matches []struct {
			Target string  `json:"target"`
			Score  float64 `json:"_score"`
		}
	}
	err := p.post(ctx, memoryPath+"search", object{
		"top_k": 2, "filter": object{"owner": object{"$eq": scope}, "source": object{"$eq": source}},
		"include_fields": []string{"target"},
		"score_by":       []object{{"type": "dense_vector", "fields": []string{"embedding"}, "values": query}},
	}, &result)
	if err != nil {
		return "", err
	}
	m := result.Matches
	if len(m) == 0 || m[0].Score < 0.97 {
		return "", nil
	}
	if len(m) > 1 && m[1].Target != m[0].Target && m[0].Score-m[1].Score < 0.02 {
		return "", nil
	}
	return m[0].Target, nil
}

type memory struct {
	label, source, target string
}

func (p *needle) remember(ctx context.Context, scope string, picks []memory) error {
	labels := make([]string, len(picks))
	for i, item := range picks {
		labels[i] = item.label
	}
	vecs, err := p.embed(ctx, labels, "query")
	if err != nil {
		return err
	}
	rows := make([]object, len(picks))
	for i, item := range picks {
		rows[i] = object{"_id": digest(scope + "\n" + item.source + "\n" + item.label), "embedding": vecs[i],
			"owner": scope, "source": item.source, "target": item.target}
	}
	var result struct {
		Count int `json:"upserted_count"`
	}
	err = p.post(ctx, memoryPath+"upsert", object{"documents": rows}, &result)
	if err != nil || result.Count != len(rows) {
		return errNeedle
	}
	return nil
}

func (p *needle) forget(ctx context.Context, scope string) error {
	return p.post(ctx, memoryPath+"delete", object{"filter": object{"owner": object{"$eq": scope}}}, nil)
}
