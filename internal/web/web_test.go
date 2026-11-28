package web

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"image"
	"image/color"
	"image/jpeg"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"reirista"
	"reirista/internal/config"
	"reirista/internal/store"
)

const pass = "correct horse battery"

type env struct {
	t   *testing.T
	ts  *httptest.Server
	c   *http.Client // owner, signed in
	pub *http.Client // anonymous visitor
	db  *store.Store
}

func newEnv(t *testing.T) *env {
	t.Helper()
	dir := t.TempDir()
	db, err := store.Open(filepath.Join(dir, "reirista.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	cfg := &config.Config{BaseURL: "http://example.test", Port: 8080, DataDir: dir, AdminUser: "admin",
		AdminPass: pass, MaxUploadMB: 5}
	s, err := New(cfg, db, reirista.Assets)
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(s)
	t.Cleanup(ts.Close)
	jar, _ := cookiejar.New(nil)
	noRedirect := func(req *http.Request, via []*http.Request) error { return http.ErrUseLastResponse }
	e := &env{t: t, ts: ts, db: db,
		c:   &http.Client{Jar: jar, CheckRedirect: noRedirect},
		pub: &http.Client{CheckRedirect: noRedirect}}
	return e
}

func (e *env) get(c *http.Client, path string) (*http.Response, string) {
	e.t.Helper()
	res, err := c.Get(e.ts.URL + path)
	if err != nil {
		e.t.Fatal(err)
	}
	b, _ := io.ReadAll(res.Body)
	res.Body.Close()
	return res, string(b)
}

func (e *env) post(path string, form url.Values) *http.Response {
	e.t.Helper()
	res, err := e.c.PostForm(e.ts.URL+path, form)
	if err != nil {
		e.t.Fatal(err)
	}
	io.Copy(io.Discard, res.Body)
	res.Body.Close()
	return res
}

var csrfRe = regexp.MustCompile(`name="csrf" value="([0-9a-f]+)"`)

func (e *env) login() string {
	e.t.Helper()
	res := e.post("/admin/login", url.Values{"user": {"admin"}, "password": {pass}, "next": {"/admin/"}})
	if res.StatusCode != http.StatusSeeOther || res.Header.Get("Location") != "/admin/" {
		e.t.Fatalf("login: %d %s", res.StatusCode, res.Header.Get("Location"))
	}
	_, body := e.get(e.c, "/admin/settings")
	m := csrfRe.FindStringSubmatch(body)
	if m == nil {
		e.t.Fatal("no csrf token on settings page")
	}
	return m[1]
}

func jpegBytes(t *testing.T, w, h int, shade uint8) []byte {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, color.RGBA{shade, uint8(x), uint8(y), 255})
		}
	}
	var buf bytes.Buffer
	jpeg.Encode(&buf, img, nil)
	return buf.Bytes()
}

func (e *env) upload(csrf, album string, files map[string][]byte) []uploadResult {
	e.t.Helper()
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	mw.WriteField("csrf", csrf)
	mw.WriteField("album", album)
	for name, data := range files {
		fw, _ := mw.CreateFormFile("files", name)
		fw.Write(data)
	}
	mw.Close()
	req, _ := http.NewRequest("POST", e.ts.URL+"/admin/upload", &body)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("X-Requested-With", "XMLHttpRequest")
	res, err := e.c.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		b, _ := io.ReadAll(res.Body)
		e.t.Fatalf("upload: %d %s", res.StatusCode, b)
	}
	var out []uploadResult
	json.NewDecoder(res.Body).Decode(&out)
	return out
}

func TestOwnerJourney(t *testing.T) {
	e := newEnv(t)

	// Visitors see an empty portfolio; the library needs a sign-in.
	if res, body := e.get(e.pub, "/"); res.StatusCode != 200 || !strings.Contains(body, "No albums yet") {
		t.Fatalf("home: %d", res.StatusCode)
	}
	if res, _ := e.get(e.pub, "/admin/"); res.StatusCode != http.StatusSeeOther {
		t.Fatalf("admin should redirect to login, got %d", res.StatusCode)
	}
	csrf := e.login()

	// Settings, album creation.
	if res := e.post("/admin/settings", url.Values{"csrf": {csrf}, "owner": {"Alex Sample"}, "bio": {"Landscapes"}}); res.StatusCode != http.StatusSeeOther {
		t.Fatalf("settings: %d", res.StatusCode)
	}
	res := e.post("/admin/albums", url.Values{"csrf": {csrf}, "title": {"Ring Road, Iceland"}})
	if loc := res.Header.Get("Location"); !strings.HasPrefix(loc, "/admin/albums/ring-road-iceland") {
		t.Fatalf("create album redirect %q", loc)
	}

	// Upload three photos straight into the album, plus a duplicate and a non-JPEG.
	a, b, c := jpegBytes(t, 600, 400, 10), jpegBytes(t, 400, 600, 90), jpegBytes(t, 900, 300, 200)
	got := e.upload(csrf, "ring-road-iceland", map[string][]byte{"a.jpg": a, "b.jpg": b, "c.jpg": c})
	if len(got) != 3 {
		t.Fatalf("want 3 results, got %+v", got)
	}
	ids := map[string]string{}
	for _, r := range got {
		if r.Error != "" || !store.ValidID(r.ID) {
			t.Fatalf("upload result %+v", r)
		}
		ids[r.Name] = r.ID
	}
	dup := e.upload(csrf, "", map[string][]byte{"again.jpg": a, "notes.png": []byte("\x89PNG\r\n\x1a\n....")})
	for _, r := range dup {
		switch r.Name {
		case "again.jpg":
			if !r.Dup || r.ID != ids["a.jpg"] {
				t.Errorf("duplicate not detected: %+v", r)
			}
		case "notes.png":
			if r.Error == "" {
				t.Error("PNG should be rejected")
			}
		}
	}

	// Public album page: title, owner, grid tiles, slideshow data.
	_, body := e.get(e.pub, "/a/ring-road-iceland/")
	for _, want := range []string{"Ring Road, Iceland", "By Alex Sample", "3 photos", `class="jtile"`, `id="album-data"`, "download.zip"} {
		if !strings.Contains(body, want) {
			t.Errorf("album page missing %q", want)
		}
	}
	if n := strings.Count(body, `class="jtile"`); n != 3 {
		t.Errorf("want 3 tiles, got %d", n)
	}
	// Home lists the album with its cover.
	if _, body := e.get(e.pub, "/"); !strings.Contains(body, "Alex Sample") || !strings.Contains(body, "/a/ring-road-iceland/") {
		t.Error("home should list the album")
	}
	// Photo page with info panel and prev/next.
	_, body = e.get(e.pub, "/a/ring-road-iceland/"+ids["b.jpg"])
	for _, want := range []string{`id="viewer"`, "Information", "400 &times; 600", "Shutter speed"} {
		if !strings.Contains(body, want) {
			t.Errorf("photo page missing %q", want)
		}
	}
	if !strings.Contains(body, "viewer-nav prev") && !strings.Contains(body, "viewer-nav next") {
		t.Error("photo page should link to neighbours")
	}

	// Media: public thumbnails served; original via album download; zip contains all three.
	if res, _ := e.get(e.pub, "/media/t/"+ids["a.jpg"]+".jpg"); res.StatusCode != 200 || res.Header.Get("Content-Type") != "image/jpeg" {
		t.Fatalf("thumb: %d", res.StatusCode)
	}
	res, orig := e.get(e.pub, "/a/ring-road-iceland/"+ids["a.jpg"]+"/original")
	if res.StatusCode != 200 || orig != string(a) || !strings.Contains(res.Header.Get("Content-Disposition"), "a.jpg") {
		t.Fatalf("original download: %d", res.StatusCode)
	}
	res, zipBody := e.get(e.pub, "/a/ring-road-iceland/download.zip")
	zr, err := zip.NewReader(strings.NewReader(zipBody), int64(len(zipBody)))
	if res.StatusCode != 200 || err != nil || len(zr.File) != 3 {
		t.Fatalf("zip: %d %v", res.StatusCode, err)
	}

	// Turning downloads off hides them from visitors.
	e.post("/admin/albums/ring-road-iceland", url.Values{"csrf": {csrf}, "action": {"save"}, "title": {"Ring Road, Iceland"}})
	if res, _ := e.get(e.pub, "/a/ring-road-iceland/download.zip"); res.StatusCode != 404 {
		t.Errorf("zip with downloads off: %d", res.StatusCode)
	}
	if res, _ := e.get(e.pub, "/a/ring-road-iceland/"+ids["a.jpg"]+"/original"); res.StatusCode != 404 {
		t.Errorf("original with downloads off: %d", res.StatusCode)
	}

	// Removing a photo from the album makes it private again.
	e.post("/admin/albums/ring-road-iceland/photos", url.Values{"csrf": {csrf}, "action": {"remove"}, "id": {ids["c.jpg"]}})
	if res, _ := e.get(e.pub, "/media/t/"+ids["c.jpg"]+".jpg"); res.StatusCode != 404 {
		t.Errorf("unpublished thumbnail served to visitor: %d", res.StatusCode)
	}
	if res, _ := e.get(e.c, "/media/t/"+ids["c.jpg"]+".jpg"); res.StatusCode != 200 {
		t.Errorf("owner should still see unpublished thumbnail: %d", res.StatusCode)
	}

	// Title edit shows on the public photo page.
	e.post("/admin/p/"+ids["a.jpg"], url.Values{"csrf": {csrf}, "title": {"Skógafoss"}, "caption": {"<b>spray</b>"}})
	_, body = e.get(e.pub, "/a/ring-road-iceland/"+ids["a.jpg"])
	if !strings.Contains(body, "Skógafoss") || strings.Contains(body, "<b>spray</b>") {
		t.Error("title should show and caption must be escaped")
	}

	// Delete needs confirmation, then removes files.
	res = e.post("/admin/photos", url.Values{"csrf": {csrf}, "action": {"delete"}, "id": {ids["c.jpg"]}})
	if res.StatusCode != 200 {
		t.Fatalf("delete without confirm should show a confirmation page, got %d", res.StatusCode)
	}
	if _, err := e.db.Photo(ids["c.jpg"]); err != nil {
		t.Fatal("photo deleted without confirmation")
	}
	e.post("/admin/photos", url.Values{"csrf": {csrf}, "action": {"delete"}, "confirm": {"1"}, "id": {ids["c.jpg"]}})
	if _, err := e.db.Photo(ids["c.jpg"]); err != store.ErrNotFound {
		t.Fatal("photo not deleted")
	}
}

func TestSecurity(t *testing.T) {
	e := newEnv(t)
	// Wrong password, then lockout after 5 failures.
	for i := 0; i < 5; i++ {
		if res := e.post("/admin/login", url.Values{"user": {"admin"}, "password": {"nope"}}); res.StatusCode != 401 {
			t.Fatalf("bad password: %d", res.StatusCode)
		}
	}
	if res := e.post("/admin/login", url.Values{"user": {"admin"}, "password": {pass}}); res.StatusCode != 429 {
		t.Fatalf("expected lockout, got %d", res.StatusCode)
	}
	e2 := newEnv(t)
	csrf := e2.login()
	// POST without the CSRF token is refused.
	if res := e2.post("/admin/settings", url.Values{"owner": {"Mallory"}}); res.StatusCode != 403 {
		t.Fatalf("missing csrf: %d", res.StatusCode)
	}
	// Cross-site login attempt is refused.
	req, _ := http.NewRequest("POST", e2.ts.URL+"/admin/login", strings.NewReader("user=admin&password=x"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Origin", "https://evil.example")
	if res, _ := e2.pub.Do(req); res.StatusCode != 403 {
		t.Fatalf("cross-site login: %d", res.StatusCode)
	}
	// Open redirects through ?next are ignored.
	if got := safeNext("//evil.example/admin/"); got != "/admin/" {
		t.Fatalf("safeNext: %q", got)
	}
	// Path tricks on media are rejected.
	for _, p := range []string{"/media/o/abcdefabcdef.jpg", "/media/t/..%2f..%2freirista.db", "/media/t/ABCDEFABCDEF.jpg"} {
		if res, _ := e2.get(e2.pub, p); res.StatusCode != 404 {
			t.Errorf("%s: %d", p, res.StatusCode)
		}
	}
	// Notices only come from the fixed list.
	if _, body := e2.get(e2.pub, "/?msg=%3Cscript%3E"); strings.Contains(body, "<script>") && strings.Contains(body, `class="notice`) {
		t.Error("arbitrary notice text rendered")
	}
	// Security headers.
	res, _ := e2.get(e2.pub, "/")
	if res.Header.Get("Content-Security-Policy") == "" || res.Header.Get("X-Content-Type-Options") != "nosniff" {
		t.Error("missing security headers")
	}
	// Sign out ends the session.
	e2.post("/admin/logout", url.Values{"csrf": {csrf}})
	if res, _ := e2.get(e2.c, "/admin/"); res.StatusCode != http.StatusSeeOther {
		t.Errorf("after logout admin should redirect, got %d", res.StatusCode)
	}
}

func TestDateRange(t *testing.T) {
	mk := func(ds ...string) []*store.Photo {
		var ps []*store.Photo
		for _, d := range ds {
			p := &store.Photo{}
			p.TakenAt, _ = parseDay(d)
			ps = append(ps, p)
		}
		return ps
	}
	cases := map[string][]*store.Photo{
		"12 September 2015":        mk("2015-09-12"),
		"12 – 16 September 2015":   mk("2015-09-16", "2015-09-12"),
		"28 Apr – 3 May 2015":      mk("2015-04-28", "2015-05-03"),
		"28 Dec 2015 – 3 Jan 2016": mk("2015-12-28", "2016-01-03"),
	}
	for want, ps := range cases {
		if got := dateRange(ps); got != want {
			t.Errorf("want %q got %q", want, got)
		}
	}
}

func parseDay(s string) (t time.Time, err error) { return time.Parse("2006-01-02", s) }

func TestTheme(t *testing.T) {
	e := newEnv(t)
	jar, _ := cookiejar.New(nil)
	c := &http.Client{Jar: jar, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

	// Default follows the system: dark.css only under prefers-color-scheme: dark.
	_, body := e.get(c, "/")
	if !strings.Contains(body, `dark.css`) || !strings.Contains(body, `media="(prefers-color-scheme: dark)"`) ||
		!strings.Contains(body, `content="light dark"`) || !strings.Contains(body, "theme-auto") {
		t.Fatal("default should follow the system theme")
	}
	// Choosing Dark sets a cookie and returns to the page.
	res, _ := e.get(c, "/theme/dark?back="+url.QueryEscape("/a/x/?page=2"))
	if res.StatusCode != http.StatusSeeOther || res.Header.Get("Location") != "/a/x/?page=2" {
		t.Fatalf("theme redirect: %d %q", res.StatusCode, res.Header.Get("Location"))
	}
	_, body = e.get(c, "/")
	if !regexp.MustCompile(`<link rel="stylesheet" href="/static/css/dark.css\?v=[0-9a-f]+">`).MatchString(body) || !strings.Contains(body, "theme-dark") {
		t.Fatal("forced dark should load dark.css for every screen")
	}
	// Light: no dark stylesheet at all.
	e.get(c, "/theme/light?back=/")
	if _, body = e.get(c, "/"); strings.Contains(body, "dark.css") {
		t.Fatal("forced light should not load dark.css")
	}
	// Auto clears the cookie.
	e.get(c, "/theme/auto?back=/")
	if _, body = e.get(c, "/"); !strings.Contains(body, "theme-auto") {
		t.Fatal("auto should restore system theme")
	}
	// Theme links carry the current page; redirects stay on this site.
	if _, body = e.get(c, "/license"); !strings.Contains(body, `href="/theme/dark?back=%2flicense"`) {
		t.Fatal("theme links should return to the current page")
	}
	for _, bad := range []string{"//evil.example/", "https://evil.example/", "/theme/dark", "javascript:alert(1)"} {
		res, _ := e.get(c, "/theme/dark?back="+url.QueryEscape(bad))
		if loc := res.Header.Get("Location"); loc != "/" {
			t.Errorf("back=%q redirected to %q", bad, loc)
		}
	}
	if res, _ := e.get(c, "/theme/purple"); res.StatusCode != 404 {
		t.Errorf("unknown theme: %d", res.StatusCode)
	}
}
