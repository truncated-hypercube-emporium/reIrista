// Package web serves the public portfolio and the owner's library.
package web

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"html/template"
	"io/fs"
	"log"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"sync"
	"time"

	"reirista/internal/config"
	"reirista/internal/media"
	"reirista/internal/store"
)

const (
	sessionCookie = "reirista_session"
	sessionTTL    = 30 * 24 * time.Hour
	pageSize      = 50  // irista's pageSize for shared galleries
	libraryPage   = 200 // owner timeline page size
)

type Server struct {
	cfg     *config.Config
	db      *store.Store
	lib     media.Library
	assets  fs.FS
	pages   map[string]*template.Template
	version string
	license string
	logins  *limiter
	mux     *http.ServeMux
}

func New(cfg *config.Config, db *store.Store, assets fs.FS) (*Server, error) {
	pages, version, err := loadTemplates(assets)
	if err != nil {
		return nil, err
	}
	lic, _ := fs.ReadFile(assets, "LICENSE")
	s := &Server{cfg: cfg, db: db, lib: media.Library{Dir: cfg.DataDir}, assets: assets, pages: pages,
		version: version, license: string(lic), logins: newLimiter(), mux: http.NewServeMux()}
	s.routes()
	return s, nil
}

func (s *Server) routes() {
	m := s.mux
	static, _ := fs.Sub(s.assets, "web/static")
	m.Handle("GET /static/", http.StripPrefix("/static/", cacheForever(http.FileServerFS(static))))
	m.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("ok\n")) })

	m.HandleFunc("GET /{$}", s.home)
	m.HandleFunc("GET /a/{slug}", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/a/"+url.PathEscape(r.PathValue("slug"))+"/", http.StatusMovedPermanently)
	})
	m.HandleFunc("GET /a/{slug}/{$}", s.album)
	m.HandleFunc("GET /a/{slug}/download.zip", s.albumZip)
	m.HandleFunc("GET /a/{slug}/{id}", s.photo)
	m.HandleFunc("GET /a/{slug}/{id}/original", s.albumOriginal)
	m.HandleFunc("GET /media/{size}/{file}", s.media)
	m.HandleFunc("GET /search", s.search)
	m.HandleFunc("GET /search/{id}", s.searchPhoto)
	m.HandleFunc("GET /license", s.licensePage)
	m.HandleFunc("GET /theme/{mode}", s.setTheme)

	m.HandleFunc("GET /admin/login", s.loginForm)
	m.HandleFunc("POST /admin/login", s.login)
	admin := func(pattern string, h http.HandlerFunc) { m.Handle(pattern, s.requireAuth(h)) }
	admin("POST /admin/logout", s.logout)
	admin("GET /admin/{$}", s.library)
	admin("GET /admin/p/{id}", s.adminPhoto)
	admin("POST /admin/p/{id}", s.adminPhotoSave)
	admin("GET /admin/p/{id}/original", s.adminOriginal)
	admin("POST /admin/photos", s.photosAction)
	admin("POST /admin/photos/edit", s.bulkSave)
	admin("GET /admin/albums", s.adminAlbums)
	admin("POST /admin/albums", s.createAlbum)
	admin("GET /admin/albums/{slug}", s.editAlbum)
	admin("POST /admin/albums/{slug}", s.saveAlbum)
	admin("POST /admin/albums/{slug}/photos", s.albumPhotosAction)
	admin("GET /admin/upload", s.uploadForm)
	admin("POST /admin/upload", s.upload)
	admin("GET /admin/settings", s.settings)
	admin("POST /admin/settings", s.saveSettings)
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("X-Frame-Options", "SAMEORIGIN")
	h.Set("Referrer-Policy", "same-origin")
	h.Set("Content-Security-Policy", "default-src 'self'; img-src 'self' data:; style-src 'self' 'unsafe-inline'; script-src 'self'; frame-ancestors 'self'; form-action 'self'; base-uri 'none'")
	// With an https public URL, the owner area only ever runs over HTTPS. Public pages
	// may also be served over plain HTTP (deploy/Caddyfile.legacy) for 2014-era devices
	// that cannot verify modern certificates; sign-in never is.
	if s.cfg.SecureCookie && !s.isHTTPS(r) && strings.HasPrefix(r.URL.Path, "/admin") {
		http.Redirect(w, r, s.cfg.BaseURL+r.URL.RequestURI(), http.StatusMovedPermanently)
		return
	}
	start := time.Now()
	rw := &statusWriter{ResponseWriter: w, status: 200}
	s.mux.ServeHTTP(rw, r)
	if !strings.HasPrefix(r.URL.Path, "/static/") && !strings.HasPrefix(r.URL.Path, "/media/") {
		log.Printf("%s %s %d %s", r.Method, r.URL.Path, rw.status, time.Since(start).Round(time.Millisecond))
	}
}

type statusWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusWriter) WriteHeader(c int) { w.status = c; w.ResponseWriter.WriteHeader(c) }

func cacheForever(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// CSS and JS are requested with ?v=<hash>; fonts and icons change rarely.
		if r.URL.Query().Get("v") != "" {
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		} else {
			w.Header().Set("Cache-Control", "public, max-age=86400")
		}
		h.ServeHTTP(w, r)
	})
}

// ---------------------------------------------------------------- page plumbing

// Page holds fields every template uses; handlers embed it in their view data.
type Page struct {
	Title, Desc, OGImage string
	BodyClass            string
	NoIndex              bool
	Notice               string
	NoticeErr            bool
	AssetVersion         string
	Owner, Bio           string
	SourceURL            string
	CSRF                 string
	// admin header
	PageTitle, Tab string
	// theme: "auto" (follow the system), "light" or "dark"
	Theme  string
	Themes []themeOption
	Back   string // current page, for the theme links to return to
}

type themeOption struct {
	Mode, Label string
	On          bool
}

const themeCookie = "reirista_theme"

func themeOf(r *http.Request) string {
	if c, err := r.Cookie(themeCookie); err == nil && (c.Value == "light" || c.Value == "dark") {
		return c.Value
	}
	return "auto"
}

func (s *Server) page(r *http.Request, title string) Page {
	src := s.cfg.SourceURL
	if src == "" {
		src = "/license"
	}
	p := Page{Title: title, AssetVersion: s.version, SourceURL: src,
		Owner: s.db.Setting("owner", "Reirista"), Bio: s.db.Setting("bio", ""),
		Theme: themeOf(r), Back: safeBack(r.URL.RequestURI())}
	for _, t := range [][2]string{{"auto", "Auto"}, {"light", "Light"}, {"dark", "Dark"}} {
		p.Themes = append(p.Themes, themeOption{t[0], t[1], t[0] == p.Theme})
	}
	if c, ok := r.Context().Value(csrfKey{}).(string); ok {
		p.CSRF = c
	}
	p.Notice = notices[r.URL.Query().Get("msg")]
	p.NoticeErr = strings.HasPrefix(r.URL.Query().Get("msg"), "err-")
	if n := r.URL.Query().Get("n"); n != "" && len(n) < 6 {
		p.Notice = strings.ReplaceAll(p.Notice, "{n}", n)
	}
	return p
}

// notices maps ?msg= keys to fixed text, so query strings never inject markup or copy.
var notices = map[string]string{
	"uploaded":   "Uploaded {n} photo(s).",
	"added":      "Added {n} photo(s) to the album.",
	"removed":    "Removed {n} photo(s) from the album.",
	"deleted":    "Deleted {n} photo(s).",
	"edited":     "Changed {n} photo(s).",
	"saved":      "Saved.",
	"cover":      "Album cover updated.",
	"album-new":  "Album created. Select photos in the Timeline and choose Add to album.",
	"album-gone": "Album deleted. Its photos are still in your library.",
	"err-none":   "Select at least one photo first.",
	"err-many":   "We can't handle a selection that large. Please select no more than 1000 photos.",
	"err-cover":  "Select exactly one photo to use as the cover.",
	"err-album":  "That album no longer exists.",
	"err-title":  "Please give the album a title.",
	"signed-out": "Signed out.",
}

func (s *Server) render(w http.ResponseWriter, name string, status int, data any) {
	b, err := render(s.pages[name], data)
	if err != nil {
		log.Printf("render %s: %v", name, err)
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	w.Write(b)
}

func (s *Server) notFound(w http.ResponseWriter, r *http.Request) {
	s.errorPage(w, r, http.StatusNotFound, "Not found", "This page or photo does not exist, or is no longer shared.")
}

func (s *Server) errorPage(w http.ResponseWriter, r *http.Request, status int, heading, msg string) {
	s.render(w, "error", status, struct {
		Page
		Heading, Message string
	}{s.page(r, heading), heading, msg})
}

func (s *Server) fail(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, store.ErrNotFound) {
		s.notFound(w, r)
		return
	}
	log.Printf("error %s %s: %v", r.Method, r.URL.Path, err)
	s.errorPage(w, r, http.StatusInternalServerError, "Something went wrong", "The error has been logged.")
}

// ---------------------------------------------------------------- auth

type csrfKey struct{}

func randHex(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}

func (s *Server) session(r *http.Request) (string, bool) {
	c, err := r.Cookie(sessionCookie)
	if err != nil || len(c.Value) != 64 {
		return "", false
	}
	csrf, err := s.db.Session(c.Value)
	return csrf, err == nil
}

func (s *Server) requireAuth(h http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		csrf, ok := s.session(r)
		if !ok {
			if r.Method == http.MethodGet {
				http.Redirect(w, r, "/admin/login?next="+url.QueryEscape(r.URL.RequestURI()), http.StatusSeeOther)
			} else {
				http.Error(w, "sign in required", http.StatusUnauthorized)
			}
			return
		}
		if r.Method == http.MethodPost && !strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/") {
			if !sameToken(r.PostFormValue("csrf"), csrf) {
				http.Error(w, "form expired: reload the page and try again", http.StatusForbidden)
				return
			}
		}
		w.Header().Set("Cache-Control", "private, no-store")
		h(w, r.WithContext(context.WithValue(r.Context(), csrfKey{}, csrf)))
	})
}

func sameToken(a, b string) bool {
	return a != "" && subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}

func (s *Server) loginForm(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.session(r); ok {
		http.Redirect(w, r, "/admin/", http.StatusSeeOther)
		return
	}
	s.renderLogin(w, r, http.StatusOK, "")
}

func (s *Server) renderLogin(w http.ResponseWriter, r *http.Request, status int, errMsg string) {
	p := s.page(r, "Sign in – Reirista")
	p.BodyClass, p.NoIndex = "app login-page", true
	s.render(w, "login", status, struct {
		Page
		Error, Next string
	}{p, errMsg, safeNext(r.FormValue("next"))})
}

func safeNext(n string) string {
	if strings.HasPrefix(n, "/admin/") && !strings.HasPrefix(n, "//") && !strings.ContainsAny(n, "\\\r\n") {
		return n
	}
	return "/admin/"
}

// isHTTPS reports whether the visitor's connection is TLS: directly, or as reported by
// a trusted reverse proxy in X-Forwarded-Proto.
func (s *Server) isHTTPS(r *http.Request) bool {
	if r.TLS != nil {
		return true
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return false
	}
	peer, err := netip.ParseAddr(host)
	return err == nil && s.cfg.Trusted(peer) && strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
}

// clientIP is the visitor's address. Behind a trusted reverse proxy it is taken from
// X-Forwarded-For, read right to left and skipping our own proxies, so a client cannot
// pick its own address by sending the header itself.
func (s *Server) clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	peer, err := netip.ParseAddr(host)
	if err != nil || !s.cfg.Trusted(peer) {
		return host
	}
	hops := strings.Split(strings.Join(r.Header.Values("X-Forwarded-For"), ","), ",")
	for i := len(hops) - 1; i >= 0; i-- {
		a, err := netip.ParseAddr(strings.TrimSpace(hops[i]))
		if err != nil {
			break // malformed: stop at the last address we could trust
		}
		if !s.cfg.Trusted(a) {
			return a.Unmap().String()
		}
		host = a.Unmap().String()
	}
	return host
}

func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	ip := s.clientIP(r)
	if !s.logins.allow(ip) {
		s.renderLogin(w, r, http.StatusTooManyRequests, "Too many attempts. Wait 15 minutes and try again.")
		return
	}
	// Login has no session yet, so it checks the request came from this site instead of a CSRF token.
	if o := r.Header.Get("Origin"); o != "" && o != "null" && !sameHost(o, r.Host) {
		http.Error(w, "cross-site login refused", http.StatusForbidden)
		return
	}
	user, pass := r.PostFormValue("user"), r.PostFormValue("password")
	uh, ph := sha256.Sum256([]byte(user)), sha256.Sum256([]byte(pass))
	wu, wp := sha256.Sum256([]byte(s.cfg.AdminUser)), sha256.Sum256([]byte(s.cfg.AdminPass))
	if subtle.ConstantTimeCompare(uh[:], wu[:])&subtle.ConstantTimeCompare(ph[:], wp[:]) != 1 {
		s.logins.fail(ip)
		time.Sleep(700 * time.Millisecond)
		s.renderLogin(w, r, http.StatusUnauthorized, "That user name and password don't match.")
		return
	}
	s.logins.reset(ip)
	token, csrf := randHex(32), randHex(16)
	if err := s.db.CreateSession(token, csrf, time.Now().Add(sessionTTL)); err != nil {
		s.fail(w, r, err)
		return
	}
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: token, Path: "/", MaxAge: int(sessionTTL.Seconds()),
		HttpOnly: true, Secure: s.cfg.SecureCookie, SameSite: http.SameSiteLaxMode})
	http.Redirect(w, r, safeNext(r.PostFormValue("next")), http.StatusSeeOther)
}

func sameHost(origin, host string) bool {
	u, err := url.Parse(origin)
	return err == nil && u.Host == host
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(sessionCookie); err == nil {
		s.db.DeleteSession(c.Value)
	}
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: "", Path: "/", MaxAge: -1, HttpOnly: true,
		Secure: s.cfg.SecureCookie, SameSite: http.SameSiteLaxMode})
	http.Redirect(w, r, "/?msg=signed-out", http.StatusSeeOther)
}

// limiter allows 5 failed sign-ins per address per 15 minutes.
type limiter struct {
	mu    sync.Mutex
	fails map[string][]time.Time
}

func newLimiter() *limiter { return &limiter{fails: map[string][]time.Time{}} }

func (l *limiter) recent(ip string) []time.Time {
	cut := time.Now().Add(-15 * time.Minute)
	var keep []time.Time
	for _, t := range l.fails[ip] {
		if t.After(cut) {
			keep = append(keep, t)
		}
	}
	l.fails[ip] = keep
	return keep
}

func (l *limiter) allow(ip string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.recent(ip)) < 5
}

func (l *limiter) fail(ip string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.fails[ip] = append(l.recent(ip), time.Now())
}

func (l *limiter) reset(ip string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.fails, ip)
}

// setTheme stores the visitor's theme choice in a cookie and returns to the page they
// were on. It is a GET link so it works without JavaScript; it only changes a display
// preference, so there is nothing to forge.
func (s *Server) setTheme(w http.ResponseWriter, r *http.Request) {
	mode := r.PathValue("mode")
	switch mode {
	case "light", "dark":
		http.SetCookie(w, &http.Cookie{Name: themeCookie, Value: mode, Path: "/", MaxAge: 365 * 24 * 3600,
			HttpOnly: true, Secure: s.cfg.SecureCookie, SameSite: http.SameSiteLaxMode})
	case "auto":
		http.SetCookie(w, &http.Cookie{Name: themeCookie, Value: "", Path: "/", MaxAge: -1,
			HttpOnly: true, Secure: s.cfg.SecureCookie, SameSite: http.SameSiteLaxMode})
	default:
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	http.Redirect(w, r, safeBack(r.URL.Query().Get("back")), http.StatusSeeOther)
}

// safeBack allows only same-site paths (no scheme, host or protocol-relative //), and
// never points back at /theme itself.
func safeBack(p string) string {
	if !strings.HasPrefix(p, "/") || strings.HasPrefix(p, "//") || strings.ContainsAny(p, "\\\r\n") ||
		strings.HasPrefix(p, "/theme/") {
		return "/"
	}
	return p
}
