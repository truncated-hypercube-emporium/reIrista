package web

import (
	"archive/zip"
	"html"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"
)

var tileRe = regexp.MustCompile(`class="jtile"`)

func tiles(body string) int { return len(tileRe.FindAllString(body, -1)) }

func TestSearchAndEmbeds(t *testing.T) {
	e := newEnv(t)
	csrf := e.login()
	e.post("/admin/albums", url.Values{"csrf": {csrf}, "title": {"Coast"}})
	ids := map[string]string{}
	for i, n := range []string{"a.jpg", "b.jpg", "private.jpg"} {
		al := "coast"
		if i == 2 {
			al = ""
		}
		ids[n] = e.upload(csrf, al, map[string][]byte{n: jpegBytes(t, 300+i, 200, uint8(i*60))})[0].ID
	}
	a, b, priv := ids["a.jpg"], ids["b.jpg"], ids["private.jpg"]
	e.post("/admin/p/"+a, url.Values{"csrf": {csrf}, "title": {`Sun "set" <i>[x]`}, "caption": {""}, "rating": {"4"}, "tags": {"gold, Secret tag"}})
	e.post("/admin/p/"+priv, url.Values{"csrf": {csrf}, "title": {"Hidden cove"}, "caption": {""}, "rating": {"5"}, "tags": {"gold, unpublished"}})
	// Saving without the new fields (older scripts) keeps rating and tags.
	e.post("/admin/p/"+a, url.Values{"csrf": {csrf}, "title": {`Sun "set" <i>[x]`}, "caption": {"warm"}})
	if p, _ := e.db.Photo(a); p.Rating != 4 {
		t.Error("rating lost")
	}

	// Visitors only ever find published photos.
	if _, body := e.get(e.pub, "/search"); tiles(body) != 2 || strings.Contains(body, priv) {
		t.Error("search with no words should list the 2 published photos")
	}
	for _, q := range []string{"q=hidden", "q=cove", "rating=5", "q=unpublished", "q=private"} {
		if _, body := e.get(e.pub, "/search?"+q); tiles(body) != 0 || !strings.Contains(body, "any photos matching") {
			t.Errorf("visitor search %q found an unpublished photo", q)
		}
	}
	for _, p := range []string{"/search/" + priv, "/search/" + priv + "?q=hidden", "/search/short", "/search/aaaaaaaaaaaa"} {
		if res, body := e.get(e.pub, p); res.StatusCode != 404 || strings.Contains(body, "Hidden cove") {
			t.Errorf("%s: %d", p, res.StatusCode)
		}
	}
	// Tags stay private until the owner shares them.
	for _, q := range []string{"q=secret", "tag=Secret+tag"} {
		_, body := e.get(e.pub, "/search?"+q)
		if want := map[string]int{"q=secret": 0, "tag=Secret+tag": 2}[q]; tiles(body) != want || strings.Contains(body, "(1)</option>") && strings.Contains(body, "Secret tag (") {
			t.Errorf("%s with private tags: %d tiles", q, tiles(body))
		}
	}
	if _, body := e.get(e.pub, "/a/coast/"+a); strings.Contains(body, "Secret tag") {
		t.Error("private tag shown to visitors")
	}
	e.post("/admin/settings", url.Values{"csrf": {csrf}, "owner": {"Alex"}, "visitors": {"1"}, "public_tags": {"1"}, "public_embed": {"1"}})
	if _, body := e.get(e.pub, "/search?tag=secret+TAG"); tiles(body) != 1 {
		t.Error("shared tag should be searchable")
	}
	if _, body := e.get(e.pub, "/search"); strings.Contains(body, "unpublished") {
		t.Error("tag of an unpublished photo offered to visitors")
	}
	_, body := e.get(e.pub, "/a/coast/"+a)
	if !strings.Contains(body, `href="/search?tag=Secret%20tag"`) || !strings.Contains(body, "4 of 5") {
		t.Error("photo page should show tags and rating")
	}

	// Results keep the search while stepping through photos, and their chips.
	_, body = e.get(e.pub, "/search?q=coast&camera=&junk=1&from=2019-99-99")
	if tiles(body) != 2 || !strings.Contains(body, "/search/"+a+"?q=coast\"") {
		t.Error("results should link with the tidy search")
	}
	_, body = e.get(e.pub, "/search/"+a+"?q=coast")
	if !strings.Contains(body, "/search/"+b+"?q=coast") || !strings.Contains(body, `href="/search?q=coast"`) {
		t.Error("photo in results should link to its neighbour and back")
	}
	if _, body = e.get(e.pub, "/search?q="+url.QueryEscape(`"><script>alert(1)</script>`)); strings.Contains(body, "<script>alert") {
		t.Error("query not escaped")
	}
	if res, _ := e.get(e.pub, "/search?q=%ff%fe&rating=99&page=-3&to=zzz&lens=%00"); res.StatusCode != 200 {
		t.Error("bad parameters:", res.StatusCode)
	}

	// Embed codes: absolute, escaped, and only where the owner allows.
	_, body = e.get(e.pub, "/a/coast/"+a)
	var codes []string
	for _, m := range regexp.MustCompile(`readonly value="([^"]*)"`).FindAllStringSubmatch(body, -1) {
		codes = append(codes, html.UnescapeString(m[1]))
	}
	page, img := "http://example.test/a/coast/"+a, "http://example.test/media/l/"+a+".jpg"
	want := []string{page, img, `<a href="` + page + `"><img src="` + img + `" alt="Sun &#34;set&#34; &lt;i&gt;[x]"></a>`,
		"[url=" + page + "][img]" + img + "[/img][/url]", `[![Sun "set" <i>\[x\]](` + img + `)](` + page + `)`}
	if strings.Join(codes, "\n") != strings.Join(want, "\n") {
		t.Errorf("codes:\n%s\nwant:\n%s", strings.Join(codes, "\n"), strings.Join(want, "\n"))
	}
	if _, body := e.get(e.pub, "/a/coast/"); !strings.Contains(body, "Share this album") {
		t.Error("album share")
	}
	if _, body := e.get(e.c, "/admin/p/"+priv); !strings.Contains(body, "Add this photo to an album to share it") || strings.Contains(body, "readonly") {
		t.Error("unpublished photo must not offer links")
	}
	e.post("/admin/settings", url.Values{"csrf": {csrf}, "owner": {"Alex"}, "visitors": {"1"}})
	for _, p := range []string{"/a/coast/", "/a/coast/" + a, "/search/" + a} {
		if _, body := e.get(e.pub, p); strings.Contains(body, "readonly") || strings.Contains(body, "Secret tag") {
			t.Errorf("%s: codes or tags shown after the owner turned them off", p)
		}
	}
	e.post("/admin/settings", url.Values{"csrf": {csrf}, "owner": {"Alex"}}) // a form without the checkboxes changes nothing
	if e.db.Setting("public_embed", "") != "0" {
		t.Error("setting changed")
	}

	// Download link in results follows the album's setting.
	if _, body := e.get(e.pub, "/search/"+a); !strings.Contains(body, "/a/coast/"+a+"/original") {
		t.Error("download should be offered")
	}
	e.post("/admin/albums/coast", url.Values{"csrf": {csrf}, "action": {"save"}, "title": {"Coast"}})
	if _, body := e.get(e.pub, "/search/"+a); strings.Contains(body, "/original") {
		t.Error("download offered though the album forbids it")
	}

	// Owner search covers everything.
	if _, body := e.get(e.c, "/admin/?q=unpublished"); tiles(body) != 1 || !strings.Contains(body, "/admin/p/"+priv+"?q=unpublished") {
		t.Error("owner search by tag")
	}
	res := e.post("/admin/p/"+priv+"?q=unpublished", url.Values{"csrf": {csrf}, "title": {"x"}, "caption": {""}})
	if loc := res.Header.Get("Location"); loc != "/admin/p/"+priv+"?msg=saved&q=unpublished" {
		t.Error("saving should keep the search:", loc)
	}
}

func TestBulkEdit(t *testing.T) {
	e := newEnv(t)
	csrf := e.login()
	var ids []string
	for i := 0; i < 3; i++ {
		ids = append(ids, e.upload(csrf, "", map[string][]byte{"same.jpg": jpegBytes(t, 300+i, 200, uint8(i*50))})[0].ID)
	}
	sel := url.Values{"csrf": {csrf}, "id": ids[:2]}
	with := func(kv ...string) url.Values {
		v := url.Values{}
		for k, x := range sel {
			v[k] = x
		}
		for i := 0; i < len(kv); i += 2 {
			v.Set(kv[i], kv[i+1])
		}
		return v
	}
	e.post("/admin/albums", url.Values{"csrf": {csrf}, "title": {"Set"}})

	// The selection bar always sends its album picker; that must not carry over.
	res, err := e.c.PostForm(e.ts.URL+"/admin/photos", with("action", "edit", "album", "set", "rating", "3", "back", "/admin/?q=a"))
	if err != nil {
		t.Fatal(err)
	}
	bb, _ := io.ReadAll(res.Body)
	body := string(bb)
	if strings.Contains(body, `value="set" selected`) || strings.Contains(body, `value="3" selected`) {
		t.Error("bulk edit starts with changes already chosen")
	}
	if res.StatusCode != 200 || !strings.Contains(body, "Edit 2 photos") || strings.Count(body, `name="id"`) != 2 || !strings.Contains(body, `name="back" value="/admin/?q=a"`) {
		t.Fatalf("edit page: %d", res.StatusCode)
	}

	res = e.post("/admin/photos/edit", with("rating", "5", "addtags", "x, y", "album", "set", "set_author", "1", "author", "Alex",
		"title", "ignored: box not ticked", "datemode", "set", "day", "2019-05-04", "clock", "09:15", "back", "/admin/?q=a&msg=deleted&n=9"))
	if loc := res.Header.Get("Location"); loc != "/admin/?msg=edited&n=2&q=a" {
		t.Error("redirect", loc)
	}
	p, _ := e.db.Photo(ids[0])
	if p.Rating != 5 || p.Author != "Alex" || p.Title != "" || p.TakenAt.Format(time.DateTime) != "2019-05-04 09:15:00" {
		t.Errorf("%+v", p)
	}
	if q, _ := e.db.Photo(ids[2]); q.Rating != 0 || q.Author != "" {
		t.Error("unselected photo changed")
	}
	e.post("/admin/photos/edit", with("datemode", "shift", "hours", "−2", "minutes", "30", "untag", "X"))
	p, _ = e.db.Photo(ids[0])
	if tags, _ := e.db.PhotoTags(ids[0]); p.TakenAt.Format("15:04") != "07:45" || strings.Join(tags, ",") != "y" || p.Rating != 5 {
		t.Error("shift/untag", p.TakenAt, tags)
	}

	// Mistakes change nothing and keep the form.
	for _, bad := range [][]string{{"datemode", "set", "day", "04/05/2019"}, {"datemode", "shift", "hours", "two"}, {"datemode", "set", "day", "2019-01-01", "clock", "25:00"},
		{"rating", "9"}, {"datemode", "??"}, {"album", "gone"}} {
		v := with(append(bad, "addtags", "oops")...)
		res, _ := e.c.PostForm(e.ts.URL+"/admin/photos/edit", v)
		b, _ := io.ReadAll(res.Body)
		if res.StatusCode != http.StatusUnprocessableEntity || !strings.Contains(string(b), `value="oops"`) || !strings.Contains(string(b), "form-err") {
			t.Errorf("%v: %d", bad, res.StatusCode)
		}
		if tags, _ := e.db.PhotoTags(ids[0]); len(tags) != 1 {
			t.Errorf("%v: changed anyway", bad)
		}
	}

	// Security: token, sign-in and redirect target.
	v := with("rating", "1")
	v.Del("csrf")
	if res := e.post("/admin/photos/edit", v); res.StatusCode != http.StatusForbidden {
		t.Error("no csrf:", res.StatusCode)
	}
	if res, _ := e.pub.PostForm(e.ts.URL+"/admin/photos/edit", with("rating", "1")); res.StatusCode != http.StatusUnauthorized {
		t.Error("signed out:", res.StatusCode)
	}
	for _, back := range []string{"https://evil.test/", "//evil.test/admin/", "/admin/\\evil", ""} {
		if loc := e.post("/admin/photos/edit", with("back", back)).Header.Get("Location"); loc != "/admin/?msg=edited&n=2" {
			t.Errorf("back %q -> %q", back, loc)
		}
	}
	if loc := e.post("/admin/photos/edit", url.Values{"csrf": {csrf}}).Header.Get("Location"); loc != "/admin/?msg=err-none" {
		t.Error("nothing selected:", loc)
	}
	many := url.Values{"csrf": {csrf}, "rating": {"1"}}
	for i := 0; i < 1001; i++ {
		many.Add("id", "aaaaaaaaaaaa")
	}
	if loc := e.post("/admin/photos/edit", many).Header.Get("Location"); loc != "/admin/?msg=err-many" {
		t.Error("too many:", loc)
	}

	// Download the selection: same file names must not collide.
	res, _ = e.c.PostForm(e.ts.URL+"/admin/photos", with("action", "download"))
	zb, _ := io.ReadAll(res.Body)
	zr, err := zip.NewReader(strings.NewReader(string(zb)), int64(len(zb)))
	if err != nil || len(zr.File) != 2 || zr.File[0].Name == zr.File[1].Name {
		t.Error("zip", err)
	}
}
