package api

import (
	"bytes"
	"crypto/subtle"
	"encoding/base64"
	"html/template"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/black-sight/lure/internal/campaigns"
	"github.com/black-sight/lure/internal/fault"
	"github.com/black-sight/lure/internal/httpinput"
	"github.com/black-sight/lure/internal/library"
	"github.com/black-sight/lure/internal/qr"
)

type page struct {
	Version, CSRF, Title, Active, Error string
	SignedIn                            bool
	Wide                                bool
	Help                                helpPage
	Overview                            library.Overview
	Code                                library.Code
	Preview                             template.URL
	CampaignData                        campaignPage
	CampaignStats                       campaigns.Dashboard
}

func (s *Server) signedIn(r *http.Request) bool {
	return s.sessions.GetString(r.Context(), "credential_id") == s.credential.Fingerprint()
}

func (s *Server) requireLogin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.signedIn(r) {
			if r.URL.Path == "/dashboard/activity" {
				failure(w, fault.Unauthorized)
			} else {
				http.Redirect(w, r, "/login", http.StatusSeeOther)
			}
			return
		}
		// Renew active sessions without interrupting normal navigation.
		if time.Since(time.Unix(s.sessions.GetInt64(r.Context(), "renewed_at"), 0)) >= 7*24*time.Hour {
			if err := s.sessions.RenewToken(r.Context()); err != nil {
				failure(w, fault.Unavailable)
				return
			}
			s.sessions.Put(r.Context(), "renewed_at", time.Now().Unix())
		}
		next.ServeHTTP(w, r)
	})
}

// Bound unauthenticated session creation and password attempts before touching the database.
func (s *Server) loginBudget(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/login" {
			s.loginMu.Lock()
			if time.Since(s.loginWindow) >= time.Minute {
				s.loginWindow, s.loginRequests = time.Now(), 0
			}
			s.loginRequests++
			allowed := s.loginRequests <= 60
			s.loginMu.Unlock()
			if !allowed {
				w.Header().Set("Retry-After", "60")
				respond(w, http.StatusTooManyRequests, map[string]string{"error": "try_again_later"})
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) loginPage(w http.ResponseWriter, r *http.Request) {
	if s.signedIn(r) {
		http.Redirect(w, r, "/dashboard", http.StatusSeeOther)
		return
	}
	s.sessions.SetDeadline(r.Context(), time.Now().Add(30*time.Minute))
	s.render(w, r, "login.html", page{Title: "Log in"}, 200)
}

func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	f, ok := s.form(w, r, "username", "password")
	if !ok {
		return
	}
	if !s.credential.Verify(f.Get("password")) || f.Get("username") != "admin" {
		s.render(w, r, "login.html", page{Title: "Log in", Error: "The username or password is incorrect."}, 401)
		return
	}
	if err := s.sessions.RenewToken(r.Context()); err != nil {
		failure(w, fault.Unavailable)
		return
	}
	s.sessions.Remove(r.Context(), "csrf")
	s.sessions.Put(r.Context(), "credential_id", s.credential.Fingerprint())
	s.sessions.Put(r.Context(), "renewed_at", time.Now().Unix())
	http.Redirect(w, r, "/dashboard", http.StatusSeeOther)
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.form(w, r); !ok {
		return
	}
	if err := s.sessions.Destroy(r.Context()); err != nil {
		failure(w, fault.Unavailable)
		return
	}
	http.Redirect(w, r, "/login", http.StatusSeeOther)
}

func (s *Server) form(w http.ResponseWriter, r *http.Request, fields ...string) (url.Values, bool) {
	f, err := httpinput.Form(w, r, append(fields, "csrf")...)
	if err != nil {
		failure(w, fault.Invalid)
		return nil, false
	}
	token := f.Get("csrf")
	if !s.credential.ValidFormToken(token, time.Now()) || subtle.ConstantTimeCompare([]byte(token), []byte(s.sessions.GetString(r.Context(), "csrf"))) != 1 {
		failure(w, fault.Forbidden)
		return nil, false
	}
	return f, true
}

func (s *Server) dashboard(w http.ResponseWriter, r *http.Request) {
	s.overview(w, r, "dashboard.html", "Dashboard", "dashboard", 0, 6)
}

func (s *Server) dashboardActivity(w http.ResponseWriter, r *http.Request) {
	s.overview(w, r, "dashboard-overview", "Dashboard", "dashboard", 0, 6)
}

func (s *Server) overview(w http.ResponseWriter, r *http.Request, name, title, active string, before uint64, limit int) {
	data, err := s.library.Overview(before, limit)
	if err != nil {
		failure(w, err)
		return
	}
	p := page{Title: title, Active: active, Overview: data}
	if active == "dashboard" {
		p.CampaignStats, err = s.campaigns.Overview()
		if err != nil {
			failure(w, err)
			return
		}
	}
	s.render(w, r, name, p, 200)
}

func (s *Server) listCodes(w http.ResponseWriter, r *http.Request) {
	var before uint64
	if value := r.PathValue("before"); value != "" {
		var err error
		before, err = parseID(value)
		if err != nil {
			failure(w, err)
			return
		}
	}
	s.overview(w, r, "codes.html", "QR codes", "codes", before, 24)
}

func (s *Server) newCode(w http.ResponseWriter, r *http.Request) {
	s.render(w, r, "new.html", page{Title: "Create QR code", Active: "codes"}, 200)
}

func (s *Server) createCode(w http.ResponseWriter, r *http.Request) {
	f, ok := s.form(w, r, "url")
	if !ok {
		return
	}
	if _, err := qr.Render(f.Get("url"), "png"); err != nil {
		s.render(w, r, "new.html", page{Title: "Create QR code", Active: "codes", Error: "Enter a valid HTTP or HTTPS web address, up to 1,024 characters. Use URL encoding for spaces and international characters."}, 400)
		return
	}
	code, err := s.library.Save(f.Get("url"))
	if err != nil {
		failure(w, err)
		return
	}
	http.Redirect(w, r, "/qr/"+strconv.FormatUint(code.ID, 10), http.StatusSeeOther)
}

func parseID(value string) (uint64, error) {
	id, err := strconv.ParseUint(value, 10, 64)
	if err != nil || id == 0 || strconv.FormatUint(id, 10) != value {
		return 0, fault.NotFound
	}
	return id, nil
}

func (s *Server) code(r *http.Request) (library.Code, error) {
	id, err := parseID(r.PathValue("id"))
	if err != nil {
		return library.Code{}, err
	}
	return s.library.Get(id)
}

func (s *Server) showCode(w http.ResponseWriter, r *http.Request) {
	code, err := s.code(r)
	if err != nil {
		failure(w, err)
		return
	}
	data, err := qr.Render(code.URL, "png")
	if err != nil {
		failure(w, err)
		return
	}
	// Only the locally rendered PNG and its fixed data-URL prefix enter this attribute.
	preview := template.URL("data:image/png;base64," + base64.StdEncoding.EncodeToString(data))
	s.render(w, r, "code.html", page{Title: "QR code", Active: "codes", Code: code, Preview: preview}, 200)
}

func (s *Server) downloadCode(w http.ResponseWriter, r *http.Request) {
	f, ok := s.form(w, r, "format")
	if !ok {
		return
	}
	code, err := s.code(r)
	if err != nil {
		failure(w, err)
		return
	}
	data, err := qr.Render(code.URL, f.Get("format"))
	if err != nil {
		failure(w, err)
		return
	}
	sendImage(w, data, f.Get("format"))
}

func (s *Server) render(w http.ResponseWriter, r *http.Request, name string, p page, status int) {
	p.Version, p.SignedIn = s.version, s.signedIn(r)
	p.CSRF = s.sessions.GetString(r.Context(), "csrf")
	if (p.SignedIn || !p.Wide) && !s.credential.ValidFormToken(p.CSRF, time.Now()) {
		p.CSRF = s.credential.FormToken(time.Now())
		s.sessions.Put(r.Context(), "csrf", p.CSRF)
	}
	var buffer bytes.Buffer
	if err := s.templates.ExecuteTemplate(&buffer, name, p); err != nil {
		failure(w, fault.Unavailable)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("X-CSRF-Token", p.CSRF)
	w.WriteHeader(status)
	_, _ = w.Write(buffer.Bytes())
}
