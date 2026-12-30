// Package participant serves only public simulation pages, never administration.
package participant

import (
	"bytes"
	"embed"
	"html/template"
	"io"
	"net/http"
	"net/url"
	"path"
	"strings"
	"sync"
	"time"

	"github.com/black-sight/lure/internal/campaigns"
)

//go:embed templates/*.html exercise.js
var files embed.FS

type Server struct {
	service   *campaigns.Service
	templates *template.Template
	origin    *url.URL
	mu        sync.Mutex
	windows   map[string]budget
	global    budget
}
type budget struct {
	start time.Time
	count int
}
type view struct {
	Landing     campaigns.Template
	Token, Mode string
}

func New(service *campaigns.Service) (http.Handler, error) {
	t, e := template.ParseFS(files, "templates/*.html")
	if e != nil {
		return nil, e
	}
	origin, e := url.Parse(service.PublicURL)
	if e != nil {
		return nil, e
	}
	s := &Server{service: service, templates: t, origin: origin, windows: make(map[string]budget)}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /assets/exercise.js", func(w http.ResponseWriter, r *http.Request) {
		data, _ := files.ReadFile("exercise.js")
		w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
		w.Write(data)
	})
	mux.HandleFunc("GET /e/{token}", s.landing)
	mux.HandleFunc("GET /e/{token}/open.gif", s.opened)
	mux.HandleFunc("POST /e/{token}/event", s.event)
	mux.HandleFunc("POST /e/{token}/continue", s.continueForm)
	mux.HandleFunc("GET /e/{token}/feedback", s.feedback)
	mux.HandleFunc("GET /e/{token}/report", s.reportPage)
	mux.HandleFunc("POST /e/{token}/report", s.report)
	mux.HandleFunc("/", missing)
	return s.boundary(mux), nil
}
func missing(w http.ResponseWriter, r *http.Request) {
	http.Error(w, "This campaign link is unavailable.", 404)
}
func (s *Server) boundary(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Robots-Tag", "noindex, nofollow, noarchive")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'self'; connect-src 'self'; style-src 'unsafe-inline'; img-src 'self'; form-action 'self'; base-uri 'none'; frame-ancestors 'none'")
		if r.Host != s.origin.Host || r.URL.RawPath != "" || r.URL.RawQuery != "" || path.Clean(r.URL.Path) != r.URL.Path {
			missing(w, r)
			return
		}
		if r.Method != "GET" && r.Method != "HEAD" {
			origin := r.Header.Get("Origin")
			site := r.Header.Get("Sec-Fetch-Site")
			if (origin != "" && origin != strings.TrimRight(s.service.PublicURL, "/") && !(origin == "null" && site == "same-origin")) || (site != "" && site != "same-origin" && site != "none") {
				http.Error(w, "Request rejected.", 403)
				return
			}
		}
		if !s.allow(r.URL.Path) {
			w.Header().Set("Retry-After", "60")
			http.Error(w, "Please try again shortly.", 429)
			return
		}
		next.ServeHTTP(w, r)
	})
}
func (s *Server) allow(p string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	if now.Sub(s.global.start) >= time.Minute {
		s.global = budget{start: now}
		for key, v := range s.windows {
			if now.Sub(v.start) >= time.Minute {
				delete(s.windows, key)
			}
		}
	}
	s.global.count++
	if s.global.count > 5000 {
		return false
	}
	key := "other"
	parts := strings.Split(p, "/")
	if len(parts) >= 3 && len(parts[2]) == 43 {
		key = parts[2]
	}
	v, ok := s.windows[key]
	if !ok && len(s.windows) >= 4096 {
		return false
	}
	if now.Sub(v.start) >= time.Minute {
		v = budget{start: now}
	}
	v.count++
	s.windows[key] = v
	return v.count <= 120
}
func (s *Server) render(w http.ResponseWriter, r *http.Request, mode string) {
	c, _, e := s.service.Lookup(r.PathValue("token"))
	if e != nil {
		missing(w, r)
		return
	}
	var b bytes.Buffer
	if s.templates.ExecuteTemplate(&b, "exercise.html", view{Landing: c.Landing, Token: r.PathValue("token"), Mode: mode}) != nil {
		http.Error(w, "Page unavailable.", 503)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Write(b.Bytes())
}
func (s *Server) landing(w http.ResponseWriter, r *http.Request) {
	if s.service.Event(r.PathValue("token"), "viewed") != nil {
		missing(w, r)
		return
	}
	s.render(w, r, "landing")
}
func (s *Server) feedback(w http.ResponseWriter, r *http.Request)   { s.render(w, r, "feedback") }
func (s *Server) reportPage(w http.ResponseWriter, r *http.Request) { s.render(w, r, "report") }
func emptyBody(w http.ResponseWriter, r *http.Request) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 1)
	defer r.Body.Close()
	b, e := io.ReadAll(r.Body)
	if e != nil || len(b) != 0 {
		http.Error(w, "Request rejected.", 400)
		return false
	}
	return true
}
func (s *Server) continueForm(w http.ResponseWriter, r *http.Request) {
	if !emptyBody(w, r) {
		return
	}
	if s.service.Event(r.PathValue("token"), "submitted") != nil {
		missing(w, r)
		return
	}
	http.Redirect(w, r, "/e/"+r.PathValue("token")+"/feedback", 303)
}
func (s *Server) report(w http.ResponseWriter, r *http.Request) {
	if !emptyBody(w, r) {
		return
	}
	if s.service.Event(r.PathValue("token"), "reported") != nil {
		missing(w, r)
		return
	}
	s.render(w, r, "reported")
}
func (s *Server) event(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Content-Type") != "application/json" {
		http.Error(w, "Request rejected.", 400)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 64)
	defer r.Body.Close()
	body, err := io.ReadAll(r.Body)
	kind := ""
	switch string(body) {
	case `{"event":"entered"}`:
		kind = "entered"
	case `{"event":"submitted"}`:
		kind = "submitted"
	}
	if err != nil || kind == "" {
		http.Error(w, "Request rejected.", 400)
		return
	}
	if s.service.Event(r.PathValue("token"), kind) != nil {
		missing(w, r)
		return
	}
	w.WriteHeader(204)
}

func (s *Server) opened(w http.ResponseWriter, r *http.Request) {
	if s.service.Event(r.PathValue("token"), "opened") != nil {
		missing(w, r)
		return
	}
	w.Header().Set("Content-Type", "image/gif")
	w.Write([]byte{'G', 'I', 'F', '8', '9', 'a', 1, 0, 1, 0, 0x80, 0, 0, 0, 0, 0, 0xff, 0xff, 0xff, 0x21, 0xf9, 4, 1, 0, 0, 0, 0, 0x2c, 0, 0, 0, 0, 1, 0, 1, 0, 0, 2, 2, 0x44, 1, 0, 0x3b})
}
