package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestPublicAPI(t *testing.T) {
	s := &server{dir: t.TempDir(), slots: make(chan struct{}, 1)}
	h := s.routes()
	call := func(endpoint, content, mediaType, origin string, want int) string {
		t.Helper()
		r := httptest.NewRequest("POST", "https://example.test/api/"+endpoint, strings.NewReader(content))
		r.Header.Set("Content-Type", mediaType)
		r.Header.Set("Origin", origin)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s: got %d, want %d", endpoint, w.Code, want)
		}
		return w.Body.String()
	}
	post := func(endpoint, content string, want int) string {
		t.Helper()
		return call(endpoint, content, "application/json", "https://example.test", want)
	}
	const demo = `{"demo":true}`
	call("scan", demo, "text/plain", "", 415)
	call("scan", demo, "application/json", "https://other.test", 403)
	for _, bad := range []string{"", `{"demo":true,"arbitrary":1}`, demo + demo, `{"repo":"http://example.com"}`, `{"demo":true,"previous":"main"}`, strings.Repeat(" ", 4100) + demo} {
		post("scan", bad, 400)
	}
	post("mend", `{"id":"../file"}`, 400)
	post("mend", `{"id":"`+strings.Repeat("a", 48)+`"}`, 410)
	lines := strings.Split(strings.TrimSpace(post("scan", demo, 200)), "\n")
	var result struct{ Report report }
	if len(lines) < 2 || json.Unmarshal([]byte(lines[len(lines)-1]), &result) != nil || len(result.Report.Items) != 3 {
		t.Fatal("missing streamed report")
	}
	req := `{"id":"` + result.Report.ID + `","picks":`
	post("mend", req+`[9,-1,-1]}`, 400)
	post("mend", req+`[-1,-1,-1]}`, 400)
	post("mend", req+`[0,0,-1],"diff":"replace"}`, 400)
	var patch repair
	if json.Unmarshal([]byte(post("mend", req+`[0,-1,1],"remember":true}`, 200)), &patch) != nil || patch.Fixed != 2 || patch.Saved != 0 || patch.After.Broken != 1 {
		t.Fatal("wrong partial patch")
	}
}

func TestCookieScope(t *testing.T) {
	r := httptest.NewRequest("POST", "https://example.test/api/scan", nil)
	r.AddCookie(&http.Cookie{Name: cookieName(homeRepo), Value: randomID()})
	if device(r, strings.ToUpper(homeRepo)) == "" || device(r, "another/repo") != "" {
		t.Fatal("expected one browser cookie per repository")
	}
	if scope("", homeRepo) != "" {
		t.Fatal("anonymous browser should have no memory")
	}
}
