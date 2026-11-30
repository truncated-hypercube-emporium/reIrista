package web

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"reirista/internal/store"
)

const maxSelection = 1000 // irista's limit

// backWith returns the owner page a form came from, with a notice to show there.
func backWith(r *http.Request, msg string, n int) string {
	u, err := url.Parse(safeNext(r.PostFormValue("back")))
	if err != nil {
		return "/admin/?msg=" + msg
	}
	q := u.Query()
	q.Del("n")
	q.Set("msg", msg)
	if n > 0 {
		q.Set("n", strconv.Itoa(n))
	}
	u.RawQuery = q.Encode()
	return u.String()
}

type bulkPage struct {
	Page
	IDs       []string
	Thumbs    []*store.Photo
	More      int
	CountText string
	Error     string
	BackTo    string
	Tags      []store.Facet
	Total     int
	Albums    []*store.Album
	Form      url.Values
}

const bulkThumbs = 24

func (s *Server) bulkForm(w http.ResponseWriter, r *http.Request, ids []string, status int, errMsg string) {
	photos, err := s.db.PhotosByID(ids)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if len(photos) == 0 {
		http.Redirect(w, r, backWith(r, "err-none", 0), http.StatusSeeOther)
		return
	}
	tags, err := s.db.TagsOn(ids)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	albums, _ := s.db.Albums()
	b := bulkPage{Page: s.adminPage(r, "Edit photos", "timeline"), Thumbs: photos, Total: len(photos), Error: errMsg,
		CountText: countText(len(photos), "photo", "photos"), BackTo: safeNext(r.PostFormValue("back")),
		Tags: tags, Albums: albums}
	if errMsg != "" {
		// Only refill what was entered on this page. The selection bar has an album picker
		// of its own: taking that over would publish photos by accident.
		b.Form = r.PostForm
	}
	for _, p := range photos {
		b.IDs = append(b.IDs, p.ID)
	}
	if len(b.Thumbs) > bulkThumbs {
		b.Thumbs, b.More = b.Thumbs[:bulkThumbs], len(photos)-bulkThumbs
	}
	b.Back = "/admin/" // this page came from a POST: theme links can't return to it
	s.render(w, "bulk", status, b)
}

// Has reports whether a checkbox was ticked (the form is shown again after a mistake).
func (b bulkPage) Has(name, value string) bool {
	for _, v := range b.Form[name] {
		if v == value {
			return true
		}
	}
	return false
}

func (b bulkPage) Val(name string) string { return b.Form.Get(name) }

func parseClock(s string) (time.Duration, bool) {
	for _, f := range []string{"15:04", "15:04:05"} {
		if t, err := time.Parse(f, s); err == nil {
			return time.Duration(t.Hour())*time.Hour + time.Duration(t.Minute())*time.Minute + time.Duration(t.Second())*time.Second, true
		}
	}
	return 0, false
}

// parseEdit reads the bulk edit form; a non-empty message explains what is wrong.
func parseEdit(r *http.Request) (store.Edit, string) {
	var e store.Edit
	text := func(name string, n int) *string {
		if r.PostFormValue("set_"+name) != "1" {
			return nil
		}
		v := limit(strings.TrimSpace(r.PostFormValue(name)), n)
		return &v
	}
	e.Title, e.Caption = text("title", 200), text("caption", 2000)
	e.Author, e.Copyright = text("author", 200), text("copyright", 200)
	if v := r.PostFormValue("rating"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 || n > 5 {
			return e, "Choose a rating from the list."
		}
		e.Rating = &n
	}
	e.AddTags = store.ParseTags(r.PostFormValue("addtags"))
	for _, t := range r.PostForm["untag"] {
		e.RemoveTags = append(e.RemoveTags, limit(t, 200))
	}
	switch r.PostFormValue("datemode") {
	case "", "keep":
	case "set":
		day, ok := parseDate(r.PostFormValue("day"))
		if !ok {
			return e, "Enter the new date as YYYY-MM-DD, for example 2019-05-04."
		}
		e.Day = &day
		if c := strings.TrimSpace(r.PostFormValue("clock")); c != "" {
			d, ok := parseClock(c)
			if !ok {
				return e, "Enter the new time as HH:MM, for example 14:30, or leave it empty."
			}
			e.Clock = &d
		}
	case "shift":
		num := func(name string, max int) (int, bool) {
			v := strings.Replace(strings.TrimSpace(r.PostFormValue(name)), "−", "-", 1)
			if v == "" {
				return 0, true
			}
			n, err := strconv.Atoi(v)
			return n, err == nil && n >= -max && n <= max
		}
		d, ok1 := num("days", 36500)
		h, ok2 := num("hours", 24*366)
		m, ok3 := num("minutes", 24*60)
		if !ok1 || !ok2 || !ok3 {
			return e, "Enter whole numbers to move the time, for example −1 hours. Use a minus sign to move it earlier."
		}
		e.Shift = time.Duration(d)*24*time.Hour + time.Duration(h)*time.Hour + time.Duration(m)*time.Minute
	default:
		return e, "Choose how to change the date."
	}
	return e, ""
}

func (s *Server) bulkSave(w http.ResponseWriter, r *http.Request) {
	ids := selectedIDs(r)
	if len(ids) == 0 {
		http.Redirect(w, r, backWith(r, "err-none", 0), http.StatusSeeOther)
		return
	}
	if len(ids) > maxSelection {
		http.Redirect(w, r, backWith(r, "err-many", 0), http.StatusSeeOther)
		return
	}
	e, msg := parseEdit(r)
	if msg != "" {
		s.bulkForm(w, r, ids, http.StatusUnprocessableEntity, msg)
		return
	}
	if slug := r.PostFormValue("album"); slug != "" {
		a, err := s.db.AlbumBySlug(slug)
		if err != nil {
			s.bulkForm(w, r, ids, http.StatusUnprocessableEntity, "That album no longer exists.")
			return
		}
		e.AlbumID = a.ID
	}
	n, err := s.db.EditPhotos(ids, e)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	http.Redirect(w, r, backWith(r, "edited", n), http.StatusSeeOther)
}
