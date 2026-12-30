package api

import (
	"embed"
	"encoding/json"
	"html/template"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"path"
	"strings"
	"sync"
	"time"

	"github.com/alexedwards/scs/v2"
	"github.com/black-sight/lure/internal/auth"
	"github.com/black-sight/lure/internal/campaigns"
	"github.com/black-sight/lure/internal/config"
	"github.com/black-sight/lure/internal/fault"
	"github.com/black-sight/lure/internal/library"
	"github.com/black-sight/lure/internal/qr"
	"github.com/black-sight/lure/internal/webassets"
)

//go:embed templates/*.html
var files embed.FS

type Server struct {
	credential       *auth.Credential
	library          *library.Store
	campaigns        *campaigns.Service
	address, version string
	templates        *template.Template
	sessions         *scs.SessionManager
	loginMu          sync.Mutex
	loginWindow      time.Time
	loginRequests    int
}

func New(credential *auth.Credential, store *library.Store, address, version string, services ...*campaigns.Service) (http.Handler, error) {
	if credential == nil || store == nil {
		return nil, fault.Configuration
	}
	if err := config.ValidateListen(address); err != nil {
		return nil, err
	}
	t, err := template.ParseFS(files, "templates/*.html")
	if err != nil {
		return nil, fault.Unavailable
	}
	sessions := scs.New()
	sessions.Store = store
	sessions.Lifetime = 14 * 24 * time.Hour
	sessions.Cookie.Name = "lure_go_session"
	sessions.Cookie.HttpOnly = true
	sessions.Cookie.Persist = true
	sessions.Cookie.SameSite = http.SameSiteLaxMode
	// Only loopback HTTP is accepted; this is not a public reverse-proxy service.
	sessions.Cookie.Secure = false
	sessions.ErrorFunc = func(w http.ResponseWriter, r *http.Request, err error) { failure(w, fault.Unavailable) }
	s := &Server{credential: credential, library: store, address: address, version: version, templates: t, sessions: sessions}
	if len(services) > 0 {
		s.campaigns = services[0]
	} else {
		s.campaigns, err = campaigns.New(store.Database(), "http://127.0.0.1:3492")
		if err != nil {
			return nil, err
		}
	}
	web := http.NewServeMux()
	web.HandleFunc("GET /help", s.help)
	web.HandleFunc("GET /help/recipients.csv", s.helpCSV)
	web.HandleFunc("GET /login", s.loginPage)
	web.HandleFunc("POST /login", s.login)
	private := func(pattern string, handler http.HandlerFunc) { web.Handle(pattern, s.requireLogin(handler)) }
	private("GET /{$}", func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, "/dashboard", http.StatusSeeOther) })
	private("GET /dashboard", s.dashboard)
	private("GET /dashboard/activity", s.dashboardActivity)
	private("POST /logout", s.logout)
	private("GET /qr", s.listCodes)
	private("GET /qr/page/{before}", s.listCodes)
	private("GET /qr/new", s.newCode)
	private("POST /qr", s.createCode)
	private("GET /qr/{id}", s.showCode)
	private("POST /qr/{id}/download", s.downloadCode)
	s.campaignRoutes(private)
	private("/", func(w http.ResponseWriter, r *http.Request) { failure(w, fault.NotFound) })
	api := http.NewServeMux()
	api.HandleFunc("GET /api/v1/health", func(w http.ResponseWriter, r *http.Request) {
		respond(w, 200, map[string]string{"status": "ok", "version": s.version})
	})
	api.HandleFunc("POST /api/v1/qr", s.generate)
	api.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) { failure(w, fault.NotFound) })
	mux := http.NewServeMux()
	mux.HandleFunc("GET /assets/{name}", s.asset)
	mux.Handle("/api/", s.apiAuth(api))
	mux.Handle("/", s.loginBudget(sessions.LoadAndSave(web)))
	return s.boundary(mux), nil
}

func (s *Server) boundary(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'self'; script-src 'self'; connect-src 'self'; img-src 'self' data:; base-uri 'none'; frame-ancestors 'none'; form-action 'self'")
		allowedHost, allowedPort, _ := net.SplitHostPort(s.address)
		host, port, err := net.SplitHostPort(r.Host)
		if err != nil || port != allowedPort || (host != allowedHost && host != "localhost") {
			failure(w, fault.Forbidden)
			return
		}
		if r.URL.RawPath != "" || r.URL.RawQuery != "" || path.Clean(r.URL.Path) != r.URL.Path {
			failure(w, fault.Invalid)
			return
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			if origin := r.Header.Get("Origin"); origin != "" && !(origin == "null" && r.Header.Get("Sec-Fetch-Site") == "same-origin") {
				u, err := url.Parse(origin)
				if err != nil || u.Scheme != "http" || u.Host != r.Host || u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" {
					failure(w, fault.Forbidden)
					return
				}
			}
			if site := r.Header.Get("Sec-Fetch-Site"); site != "" && site != "same-origin" && site != "none" {
				failure(w, fault.Forbidden)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) apiAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		value := ""
		if header := r.Header.Get("Authorization"); strings.HasPrefix(header, "Bearer ") {
			value = strings.TrimPrefix(header, "Bearer ")
		} else if user, password, ok := r.BasicAuth(); ok && user == "admin" {
			value = password
		}
		if !s.credential.Verify(value) {
			failure(w, fault.Unauthorized)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) generate(w http.ResponseWriter, r *http.Request) {
	media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || media != "application/json" {
		failure(w, fault.Invalid)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	defer r.Body.Close()
	var input struct {
		URL    string `json:"url"`
		Format string `json:"format"`
	}
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if decoder.Decode(&input) != nil || decoder.Decode(new(any)) != io.EOF {
		failure(w, fault.Invalid)
		return
	}
	data, err := qr.Render(input.URL, input.Format)
	if err != nil {
		failure(w, err)
		return
	}
	if _, err := s.library.Save(input.URL); err != nil {
		failure(w, err)
		return
	}
	sendImage(w, data, input.Format)
}

func sendImage(w http.ResponseWriter, data []byte, format string) {
	contentType := "image/png"
	if format == "svg" {
		contentType = "image/svg+xml"
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Disposition", `attachment; filename="lure-qr.`+format+`"`)
	_, _ = w.Write(data)
}

func (s *Server) asset(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	contentType := ""
	switch name {
	case "app.css":
		contentType = "text/css; charset=utf-8"
	case "dashboard.js":
		contentType = "text/javascript; charset=utf-8"
	case "blacksight.svg":
		contentType = "image/svg+xml"
	default:
		failure(w, fault.NotFound)
		return
	}
	data, err := webassets.Files.ReadFile(name)
	if err != nil {
		failure(w, fault.NotFound)
		return
	}
	w.Header().Set("Content-Type", contentType)
	_, _ = w.Write(data)
}

func failure(w http.ResponseWriter, err error) {
	code := fault.Code(err)
	status := 500
	switch code {
	case fault.Invalid:
		status = 400
	case fault.Unauthorized:
		status = 401
	case fault.Forbidden:
		status = 403
	case fault.NotFound:
		status = 404
	case fault.Unavailable:
		status = 503
	case fault.Conflict:
		status = 409
	}
	respond(w, status, map[string]string{"error": string(code)})
}

func respond(w http.ResponseWriter, status int, value any) {
	data, err := json.Marshal(value)
	if err != nil {
		data = []byte(`{"error":"service_unavailable"}`)
		status = 500
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_, _ = w.Write(append(data, '\n'))
}
