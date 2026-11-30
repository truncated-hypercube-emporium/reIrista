package web

import (
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"reirista/internal/layout"
	"reirista/internal/store"
)

// filterKeys are the query parameters that describe a search, in display order.
var filterKeys = []string{"q", "camera", "lens", "tag", "rating", "from", "to"}

const dayFormat = "2006-01-02"

func parseDate(s string) (time.Time, bool) {
	t, err := time.Parse(dayFormat, strings.TrimSpace(s))
	return t, err == nil && t.Year() > 1800 && t.Year() < 3000
}

// parseFilter reads a search from the query string. It returns the filter and its clean
// query values: unknown, empty and invalid parameters are dropped.
func parseFilter(r *http.Request, public, tags bool) (store.Filter, url.Values) {
	q := r.URL.Query()
	f := store.Filter{Public: public, Tags: tags}
	v := url.Values{}
	get := func(k string, n int) string {
		s := limit(strings.Join(strings.Fields(strings.ToValidUTF8(q.Get(k), "")), " "), n)
		if s != "" {
			v.Set(k, s)
		}
		return s
	}
	f.Text = get("q", 200)
	// Exact matches: only tidy the ends, the stored value may contain double spaces.
	exact := func(k string) string {
		s := strings.ToValidUTF8(q.Get(k), "")
		if s != "" && len(s) <= 200 {
			v.Set(k, s)
			return s
		}
		return ""
	}
	f.Camera, f.Lens = exact("camera"), exact("lens")
	if tags {
		f.Tag = get("tag", 200)
	}
	if n, err := strconv.Atoi(q.Get("rating")); err == nil && n >= 1 && n <= 5 {
		f.MinRating = n
		v.Set("rating", strconv.Itoa(n))
	}
	if t, ok := parseDate(q.Get("from")); ok {
		f.From = t
		v.Set("from", t.Format(dayFormat))
	}
	if t, ok := parseDate(q.Get("to")); ok {
		f.To = t
		v.Set("to", t.Format(dayFormat))
	}
	return f, v
}

// withQuery appends query values to a path.
func withQuery(path string, v url.Values) string {
	if len(v) == 0 {
		return path
	}
	return path + "?" + v.Encode()
}

func withPage(path string, v url.Values, page int) string {
	c := url.Values{"page": {strconv.Itoa(page)}}
	for k, x := range v {
		c[k] = x
	}
	return withQuery(path, c)
}

type chip struct{ Label, Href string }

// filterView is the search form and its "Your filters" list.
type filterView struct {
	Action                string
	Placeholder           string
	F                     store.Filter
	From, To              string
	Cameras, Lenses, Tags []store.Facet
	Ratings               []int
	Chips                 []chip
	Open                  bool // the filter fields start open
	Focus                 bool
}

func starText(n int) string {
	if n == 5 {
		return "★★★★★"
	}
	return strings.Repeat("★", n) + " or more"
}

func (s *Server) filterView(action string, f store.Filter, v url.Values) (*filterView, error) {
	fv := &filterView{Action: action, F: f, From: v.Get("from"), To: v.Get("to"), Ratings: []int{1, 2, 3, 4, 5}, Focus: len(v) == 0}
	var err error
	if fv.Cameras, fv.Lenses, fv.Tags, err = s.db.Facets(f.Public); err != nil {
		return nil, err
	}
	fv.Placeholder = "Search by title, camera or lens"
	if f.Tags {
		fv.Placeholder = "Search by tag, camera or lens" // irista's own label
	} else {
		fv.Tags = nil
	}
	// A filter value nobody has any more must stay visible in the form.
	keep := func(list []store.Facet, val string) []store.Facet {
		if val == "" {
			return list
		}
		for _, x := range list {
			if strings.EqualFold(x.Value, val) {
				return list
			}
		}
		return append(list, store.Facet{Value: val})
	}
	fv.Cameras, fv.Lenses = keep(fv.Cameras, f.Camera), keep(fv.Lenses, f.Lens)
	if f.Tags {
		fv.Tags = keep(fv.Tags, f.Tag)
	}
	for _, k := range filterKeys {
		val := v.Get(k)
		if val == "" {
			continue
		}
		label := val
		switch k {
		case "q":
			label = "“" + val + "”"
		case "tag":
			label = "Tag: " + val
		case "rating":
			label = starText(f.MinRating)
		case "from":
			label = "From " + fmtDay(f.From)
		case "to":
			label = "To " + fmtDay(f.To)
		}
		rest := url.Values{}
		for kk, x := range v {
			if kk != k {
				rest[kk] = x
			}
		}
		href := withQuery(action, rest)
		if len(rest) == 0 {
			href = action + "?find=1"
		}
		fv.Chips = append(fv.Chips, chip{label, href})
		fv.Open = fv.Open || k != "q"
	}
	return fv, nil
}

func (s *Server) flag(key string, def bool) bool {
	d := "0"
	if def {
		d = "1"
	}
	return s.db.Setting(key, d) == "1"
}

func (s *Server) publicTags() bool { return s.flag("public_tags", false) }

// search is the visitors' search page over every published photo.
func (s *Server) search(w http.ResponseWriter, r *http.Request) {
	f, v := parseFilter(r, true, s.publicTags())
	pg := pageNum(r)
	photos, total, err := s.db.Search(f, pageSize, (pg-1)*pageSize)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	fv, err := s.filterView("/search", f, v)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	var tiles []Tile
	for _, ph := range photos {
		tiles = append(tiles, photoTile("photo", ph, withQuery("/search/"+ph.ID, v)))
	}
	next := ""
	if pg*pageSize < total {
		next = withPage("/search", v, pg+1)
	}
	p := s.page(r, "Search – "+s.db.Setting("owner", "Reirista"))
	p.NoIndex = true
	s.render(w, "search", http.StatusOK, struct {
		Page
		Find      *filterView
		CountText string
		Grid      *Grid
		Next      string
	}{p, fv, countText(total, "photo", "photos"), buildGrid(tiles, layout.Image, 0), next})
}

// searchPhoto shows one search result; previous and next stay within the results.
func (s *Server) searchPhoto(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !store.ValidID(id) {
		s.notFound(w, r)
		return
	}
	f, v := parseFilter(r, true, s.publicTags())
	list, _, err := s.db.Search(f, 1_000_000, 0)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	ph, err := s.db.Photo(id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	a, err := s.db.PublicAlbumOf(id, false)
	if err != nil { // not published
		s.fail(w, r, err)
		return
	}
	p := s.page(r, "Search")
	p.NoIndex = true
	pv := newPhotoView(p, ph, list, "/search/", withQuery("", v), withQuery("/search", v))
	if ph.Title != "" {
		pv.Title = ph.Title + " – " + p.Owner
	}
	if d, err := s.db.PublicAlbumOf(id, true); err == nil {
		pv.Download = "/a/" + d.Slug + "/" + id + "/original"
	}
	s.publicExtras(&pv, a)
	s.render(w, "photo", http.StatusOK, pv)
}

// publicExtras fills in what visitors may see besides the photo: its tags (if shared)
// and its links.
func (s *Server) publicExtras(v *photoView, a *store.Album) {
	if s.publicTags() {
		v.Tags, _ = s.db.PhotoTags(v.Photo.ID)
		v.TagBase = "/search"
	}
	if s.flag("public_embed", true) {
		v.Embeds = s.photoEmbeds(v.Photo, a)
	}
}

// ---------------------------------------------------------------- links and embed codes

type embed struct{ Label, Code string }

func mdEscape(s string) string {
	return strings.NewReplacer(`\`, `\\`, `[`, `\[`, `]`, `\]`, "\n", " ", "\r", " ").Replace(s)
}

func embedCodes(page, image, alt string) []embed {
	alt = strings.Join(strings.Fields(alt), " ")
	return []embed{
		{"Link", page},
		{"Image", image},
		{"HTML", fmt.Sprintf(`<a href="%s"><img src="%s" alt="%s"></a>`, htmlEscape(page), htmlEscape(image), htmlEscape(alt))},
		{"BBCode", "[url=" + page + "][img]" + image + "[/img][/url]"},
		{"Markdown", "[![" + mdEscape(alt) + "](" + image + ")](" + page + ")"},
	}
}

func (s *Server) photoEmbeds(ph *store.Photo, a *store.Album) []embed {
	alt := ph.Title
	if alt == "" {
		alt = a.Title
	}
	return embedCodes(s.abs("/a/"+a.Slug+"/"+ph.ID), s.abs("/media/l/"+ph.ID+".jpg"), alt)
}

func (s *Server) albumEmbeds(a *store.Album) []embed {
	if a.Count == 0 || a.CoverID == "" {
		return nil
	}
	return embedCodes(s.abs("/a/"+a.Slug+"/"), s.abs("/media/l/"+a.CoverID+".jpg"), a.Title)
}
