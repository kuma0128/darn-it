package main

import (
	"context"
	"crypto/rand"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"log"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

//go:embed web
var assets embed.FS

func cookieName(repo string) string {
	return "darn_choice_" + digest(strings.ToLower(repo))[:16]
}

var idPattern = regexp.MustCompile(`^[a-f0-9]{48}$`)

func randomID() string {
	var b [24]byte
	rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

type server struct {
	dir      string
	onSprite bool
	slots    chan struct{}
	mu       sync.Mutex
	minute   int64
	requests int
}

func main() {
	listen := flag.String("listen", "127.0.0.1:8080", "HTTP address")
	state := flag.String("state", ".darn", "location of disposable scan receipts and rankings")
	live := flag.Bool("sprite", false, "use the Pinecone connector inside a Fly.io Sprite")
	flag.Parse()
	if err := os.MkdirAll(*state, 0700); err != nil {
		log.Fatal(err)
	}
	s := server{dir: *state, onSprite: *live, slots: make(chan struct{}, 3)}
	h := http.Server{Addr: *listen, Handler: s.routes(), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 12 * time.Second, WriteTimeout: 50 * time.Second, IdleTimeout: 30 * time.Second, MaxHeaderBytes: 16384}
	log.Println("Darn It! listening on", *listen)
	log.Fatal(h.ListenAndServe())
}

func (s *server) routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/scan", s.scan)
	mux.HandleFunc("POST /api/mend", s.apply)
	mux.HandleFunc("POST /api/forget", s.forget)
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, r *http.Request) { fmt.Fprintln(w, "ok") })
	web, _ := fs.Sub(assets, "web")
	static := http.FileServerFS(web)
	mux.HandleFunc("GET /", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" && strings.HasSuffix(r.URL.Path, "/") {
			http.NotFound(w, r)
			return
		}
		switch filepath.Ext(r.URL.Path) {
		case ".webp", ".woff2", ".png", ".mp4", ".svg":
			w.Header().Set("Cache-Control", "public, max-age=3600")
		default:
			w.Header().Set("Cache-Control", "no-cache")
		}
		static.ServeHTTP(w, r)
	})
	return http.NewCrossOriginProtection().Handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
		h.Set("Content-Security-Policy", "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data: blob:; media-src 'self' blob:; frame-ancestors 'none'; base-uri 'none'; form-action 'self'; object-src 'none'")
		if strings.HasPrefix(r.URL.Path, "/api/") {
			h.Set("Cache-Control", "no-store")
			h.Set("Content-Type", "application/json; charset=utf-8")
			format, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
			if format != "application/json" {
				fail(w, "Expected a JSON request.", 415)
				return
			}
			if !s.admit() {
				fail(w, "Too many requests. Please try again next minute.", 429)
				return
			}
			select {
			case s.slots <- struct{}{}:
				defer func() { <-s.slots }()
			default:
				fail(w, "All three needles are busy. Try again in a moment.", 503)
				return
			}
			r.Body = http.MaxBytesReader(w, r.Body, 4096)
			ctx, cancel := context.WithTimeout(r.Context(), 38*time.Second)
			defer cancel()
			r = r.WithContext(ctx)
		}
		mux.ServeHTTP(w, r)
	}))
}

// Backstop the free Sprite. No client IPs, analytics or account information
// are needed to enforce a bounded amount of work.
func (s *server) admit() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now().Unix() / 60
	if s.minute != now {
		s.minute = now
		s.requests = 0
		files, _ := os.ReadDir(s.dir)
		for _, f := range files {
			n := f.Name()
			if !strings.HasSuffix(n, ".json") || (!strings.HasPrefix(n, "scan-") && !strings.HasPrefix(n, "rank-")) {
				continue
			}
			ttl := 24 * time.Hour
			if strings.HasPrefix(n, "rank-") {
				ttl = 14 * 24 * time.Hour
			}
			if info, err := f.Info(); err == nil && time.Since(info.ModTime()) > ttl {
				_ = os.Remove(filepath.Join(s.dir, n))
			}
		}
	}
	s.requests++
	return s.requests <= 90
}

func send(w http.ResponseWriter, body any) { _ = json.NewEncoder(w).Encode(body) }
func fail(w http.ResponseWriter, msg string, status int) {
	w.WriteHeader(status)
	send(w, object{"error": msg})
}
func body(r *http.Request, v any) bool {
	d := json.NewDecoder(r.Body)
	d.DisallowUnknownFields()
	return d.Decode(v) == nil && d.Decode(&struct{}{}) == io.EOF
}

func device(r *http.Request, repo string) string {
	c, err := r.Cookie(cookieName(repo))
	if err != nil || !idPattern.MatchString(c.Value) {
		return ""
	}
	return c.Value
}

func scope(id, repo string) string {
	if id == "" {
		return ""
	}
	return digest(id + "\n" + strings.ToLower(repo))
}

func (s *server) scan(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Repo, Previous string
		Demo           bool
	}
	if !body(r, &req) {
		fail(w, "Enter a repository or try the demo.", 400)
		return
	}
	repo, err := repoName(req.Repo)
	if req.Demo {
		repo = homeRepo
	} else if err != nil {
		fail(w, errRepo.Error(), 400)
		return
	}
	if req.Previous != "" && !commitRE.MatchString(req.Previous) {
		fail(w, "Invalid previous revision.", 400)
		return
	}
	w.Header().Set("Content-Type", "application/x-ndjson")
	emit := func(msg string) { send(w, object{"step": msg}); _ = http.NewResponseController(w).Flush() }
	a := agent{emit: emit, scope: scope(device(r, repo), repo)}
	if s.onSprite {
		a.pc = openNeedle(s.dir)
	}
	ctx := r.Context()
	if req.Demo {
		emit("Opening two pinned Git snapshots of the North Pole manual.")
		a.t = sampleTree("after")
		a.old = sampleTree("before")
	} else {
		emit("Reading the default branch from GitHub without running its code.")
		a.t, err = getTree(ctx, repo, "HEAD")
		if err != nil {
			send(w, object{"error": err.Error()})
			return
		}
		if req.Previous != "" && req.Previous != a.t.rev {
			emit("Reading the last revision you checked in this browser.")
			a.old, err = getTree(ctx, repo, req.Previous)
		}
	}
	rep := a.inspect(ctx)
	rep.Demo = req.Demo
	if !req.Demo && err != nil {
		rep.Notice = append(rep.Notice, "Previous snapshot unavailable. Checked the current revision only.")
	}
	if !s.onSprite {
		rep.Notice = append(rep.Notice, "Local mode. Path checks work, Pinecone is disconnected.")
	}
	rep.ID = randomID()
	if ctx.Err() != nil {
		send(w, object{"error": "This scan timed out. Try again or use a smaller repository."})
		return
	}
	b, e := json.Marshal(rep)
	if e != nil || os.WriteFile(filepath.Join(s.dir, "scan-"+rep.ID+".json"), b, 0600) != nil {
		send(w, object{"error": "Couldn’t save this scan. Please retry."})
		return
	}
	send(w, object{"report": rep})
}

func (s *server) apply(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ID       string
		Picks    []int
		Remember bool
	}
	if !body(r, &req) || !idPattern.MatchString(req.ID) {
		fail(w, errPick.Error(), 400)
		return
	}
	b, err := os.ReadFile(filepath.Join(s.dir, "scan-"+req.ID+".json"))
	var rep report
	if err != nil || json.Unmarshal(b, &rep) != nil || rep.ID != req.ID {
		fail(w, errStale.Error(), 410)
		return
	}
	ctx := r.Context()
	var t *tree
	if rep.Demo {
		t = sampleTree("after")
	} else {
		t, err = getTree(ctx, rep.Repo, rep.Rev)
		if err != nil {
			fail(w, err.Error(), 502)
			return
		}
	}
	fix, learn, err := mend(ctx, t, &rep, req.Picks)
	if err != nil {
		code := 422
		if errors.Is(err, errPick) {
			code = 400
		}
		fail(w, err.Error(), code)
		return
	}
	if s.onSprite && req.Remember && len(learn) > 0 {
		id := device(r, rep.Repo)
		if id == "" {
			id = randomID()
		}
		if err := openNeedle(s.dir).remember(ctx, scope(id, rep.Repo), learn); err == nil {
			http.SetCookie(w, &http.Cookie{Name: cookieName(rep.Repo), Value: id, Path: "/api/", HttpOnly: true, Secure: true, SameSite: http.SameSiteStrictMode, MaxAge: 30 * 86400})
			fix.Saved = len(learn)
		} else {
			fix.Notice = "Your patch passed. I couldn’t confirm saving your choice in Pinecone."
		}
	}
	send(w, fix)
}

func (s *server) forget(w http.ResponseWriter, r *http.Request) {
	var req struct{ Repo string }
	if !body(r, &req) {
		fail(w, errRepo.Error(), 400)
		return
	}
	repo, err := repoName(req.Repo)
	if err != nil {
		fail(w, errRepo.Error(), 400)
		return
	}
	if id := device(r, repo); id != "" && s.onSprite {
		if openNeedle(s.dir).forget(r.Context(), scope(id, repo)) != nil {
			fail(w, "I couldn’t forget this repository yet. Please try again.", 502)
			return
		}
		http.SetCookie(w, &http.Cookie{Name: cookieName(repo), Path: "/api/", HttpOnly: true, Secure: true, SameSite: http.SameSiteStrictMode, MaxAge: -1})
	}
	send(w, object{"forgotten": true})
}
