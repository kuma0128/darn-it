package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// Use the same gateway protocol as the live agent, with two fake dimensions
// that make the nearest vector the wrong landing site.
func TestSearchAndPersonalChoice(t *testing.T) {
	ctx := t.Context()
	owner := scope("my browser", homeRepo)
	reranks := 0
	var stored map[string]string
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.Header.Get("X-Pinecone-Api-Version") != pineVersion || r.Header.Get("Api-Key") != "" {
			t.Error("unexpected gateway request")
		}
		var req struct {
			Inputs, Documents []map[string]json.RawMessage
			Filter            map[string]map[string]string
			Query             string
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
			return
		}
		field := func(row map[string]json.RawMessage, k string) string {
			var s string
			if err := json.Unmarshal(row[k], &s); err != nil {
				t.Error(k, err)
			}
			return s
		}
		switch r.URL.Path {
		case "/embed":
			rows := []object{}
			for _, row := range req.Inputs {
				v := make(embedding, 1024)
				switch field(row, "text") {
				case "landing in heavy fog", "Emergency landing sites", "returns":
					v[0] = 1
				case "Touchdown in poor visibility":
					v[0], v[1] = 0.8, 0.6
				default:
					v[1] = 1
				}
				rows = append(rows, object{"values": v})
			}
			send(w, object{"data": rows})
		case "/rerank":
			reranks++
			if len(req.Documents) != 5 || field(req.Documents[0], "text") != "Emergency landing sites" || req.Query != "landing in heavy fog" {
				t.Error("unexpected shortlist")
			}
			var ranks []rank
			for i, row := range req.Documents {
				score := 0.05
				if field(row, "text") == "Touchdown in poor visibility" {
					score = 0.98
				}
				ranks = append([]rank{{Index: i, Score: score}}, ranks...)
			}
			send(w, object{"data": ranks})
		case "/" + memoryPath + "upsert":
			row := req.Documents[0]
			stored = map[string]string{}
			for _, k := range []string{"_id", "owner", "source", "target"} {
				stored[k] = field(row, k)
				if len(stored[k]) != 64 {
					t.Error("expected digest", k)
				}
			}
			if len(row) != 5 || len(row["embedding"]) == 0 || stored["owner"] != owner {
				t.Error("unexpected memory fields")
			}
			send(w, object{"upserted_count": 1})
		case "/" + memoryPath + "search":
			var hits []object
			if stored != nil && stored["owner"] == req.Filter["owner"]["$eq"] && stored["source"] == req.Filter["source"]["$eq"] {
				hits = append(hits, object{"target": stored["target"], "_score": 0.999})
			}
			send(w, object{"matches": hits})
		case "/" + memoryPath + "delete":
			if req.Filter["owner"]["$eq"] != owner {
				t.Error("missing owner filter")
			}
			stored = nil
			send(w, object{})
		default:
			t.Error("unexpected route", r.URL.Path)
		}
	}))
	defer mock.Close()
	pc := openNeedle(t.TempDir())
	pc.base = mock.URL + "/"
	current, previous := sampleTree("after"), sampleTree("before")
	scan := func(scope string) *report {
		return (&agent{t: current, old: previous, pc: pc, scope: scope, emit: func(string) {}}).inspect(ctx)
	}
	first := scan("")
	fog := first.Items[1]
	if fog.Method != "semantic" || fog.Pick != 0 || fog.Options[0].Title != "Touchdown in poor visibility" || !strings.Contains(fog.Why, "Emergency landing sites") || first.Ranked != 1 {
		t.Fatalf("unexpected decision: %+v", fog)
	}
	fix, learn, err := mend(ctx, current, first, []int{0, 0, 1})
	if err != nil || fix.After.Valid != 5 || len(learn) != 1 {
		t.Fatalf("repair failed %v %+v", err, fix)
	}
	if err := pc.remember(ctx, owner, learn); err != nil {
		t.Fatal(err)
	}
	next := scan(owner)
	if next.Recalled != 1 || next.Items[2].Options[0].Link != "toys/returns.md" || next.Cached != 1 || reranks != 1 {
		t.Fatalf("recall failed %+v", next)
	}
	for _, other := range []string{scope("another browser", homeRepo), scope("my browser", "other/repo")} {
		if report := scan(other); report.Recalled != 0 || report.Items[2].Pick != -1 {
			t.Error("scope leak")
		}
	}
	stored["target"] = digest("retired document")
	if scan(owner).Items[2].Pick != -1 {
		t.Error("used a vanished destination")
	}
	if err := pc.forget(ctx, owner); err != nil || stored != nil {
		t.Error("forget failed", err)
	}
}

func TestUnavailableConnectorKeepsExactPaths(t *testing.T) {
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "unavailable", http.StatusServiceUnavailable)
	}))
	defer gateway.Close()
	pc := openNeedle(t.TempDir())
	pc.base = gateway.URL + "/"
	a := agent{t: sampleTree("after"), old: sampleTree("before"), pc: pc, emit: func(string) {}}
	r := a.inspect(t.Context())
	if r.Connected || len(r.Notice) == 0 || r.Items[0].Pick != 0 || r.Items[1].Pick != -1 || r.Items[2].Pick != -1 {
		t.Error("fallback failed")
	}
	if validRanks([]rank{{Index: 0}, {Index: 0}}, 2) || validRanks([]rank{{Index: 4}}, 1) {
		t.Error("bad rerank response accepted")
	}
}

func TestAmbiguousMemoryStaysOpen(t *testing.T) {
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		send(w, object{"matches": []object{{"target": "a", "_score": 0.99}, {"target": "b", "_score": 0.988}}})
	}))
	defer mock.Close()
	pc := openNeedle(t.TempDir())
	pc.base = mock.URL + "/"
	if got, err := pc.recall(t.Context(), "scope", "link", embedding{1}); err != nil || got != "" {
		t.Fatal("picked a tie")
	}
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := pc.recall(cancelled, "scope", "link", embedding{1}); !errors.Is(err, errNeedle) {
		t.Fatal("unexpected connector error")
	}
}
