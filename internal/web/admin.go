package web

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"reirista/internal/layout"
	"reirista/internal/store"
)

func (s *Server) adminPage(r *http.Request, title, tab string) Page {
	p := s.page(r, title+" – Reirista")
	p.BodyClass, p.NoIndex, p.PageTitle, p.Tab = "app", true, title, tab
	return p
}

type dateGroup struct {
	Label string
	Grid  *Grid
}

func (s *Server) library(w http.ResponseWriter, r *http.Request) {
	pg := pageNum(r)
	f, v := parseFilter(r, false, true)
	photos, total, err := s.db.Search(f, libraryPage, (pg-1)*libraryPage)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	var find *filterView
	if len(v) > 0 || r.URL.Query().Get("find") == "1" {
		if find, err = s.filterView("/admin/", f, v); err != nil {
			s.fail(w, r, err)
			return
		}
	}
	albums, _ := s.db.Albums()
	var groups []dateGroup
	var cur []Tile
	var curDay string
	seen := 0
	flush := func() {
		if len(cur) > 0 {
			groups = append(groups, dateGroup{curDay, buildGrid(cur, layout.Image, seen)})
			seen += len(cur)
			cur = nil
		}
	}
	for _, ph := range photos {
		day := fmtDay(ph.TakenAt)
		if day != curDay {
			flush()
			curDay = day
		}
		cur = append(cur, photoTile("pick", ph, withQuery("/admin/p/"+ph.ID, v)))
	}
	flush()
	next := ""
	if pg*libraryPage < total {
		next = withPage("/admin/", v, pg+1)
	}
	s.render(w, "library", http.StatusOK, struct {
		Page
		Groups    []dateGroup
		Albums    []*store.Album
		InAlbum   bool
		Next      string
		Find      *filterView
		CountText string
	}{s.adminPage(r, "Photos", "timeline"), groups, albums, false, next, find, countText(total, "photo", "photos")})
}

func (s *Server) adminPhoto(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !store.ValidID(id) {
		s.notFound(w, r)
		return
	}
	ph, err := s.db.Photo(id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	f, q := parseFilter(r, false, true)
	all, _, err := s.db.Search(f, 1_000_000, 0)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	p := s.adminPage(r, "Photo", "timeline")
	p.BodyClass = ""
	v := newPhotoView(p, ph, all, "/admin/p/", withQuery("", q), withQuery("/admin/", q))
	v.Download = "/admin/p/" + ph.ID + "/original"
	v.Edit = withQuery("/admin/p/"+ph.ID, q)
	if v.Tags, err = s.db.PhotoTags(ph.ID); err != nil {
		s.fail(w, r, err)
		return
	}
	if a, err := s.db.PublicAlbumOf(ph.ID, false); err == nil {
		v.Embeds = s.photoEmbeds(ph, a)
	} else {
		v.EmbedNote = "Add this photo to an album to share it."
	}
	s.render(w, "photo", http.StatusOK, v)
}

func (s *Server) adminPhotoSave(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !store.ValidID(id) {
		s.notFound(w, r)
		return
	}
	title := limit(strings.TrimSpace(r.PostFormValue("title")), 200)
	caption := limit(strings.TrimSpace(r.PostFormValue("caption")), 2000)
	e := store.Edit{Title: &title, Caption: &caption}
	if n, err := strconv.Atoi(r.PostFormValue("rating")); err == nil && n >= 0 && n <= 5 {
		e.Rating = &n
	}
	if _, ok := r.PostForm["tags"]; ok {
		tags := store.ParseTags(r.PostFormValue("tags"))
		e.SetTags = &tags
	}
	if _, err := s.db.EditPhotos([]string{id}, e); err != nil {
		s.fail(w, r, err)
		return
	}
	_, q := parseFilter(r, false, true)
	q.Set("msg", "saved")
	http.Redirect(w, r, withQuery("/admin/p/"+id, q), http.StatusSeeOther)
}

func (s *Server) adminOriginal(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	ph, err := s.db.Photo(id)
	if err != nil || !store.ValidID(id) {
		s.notFound(w, r)
		return
	}
	serveFile(w, r, s.lib.OriginalPath(id), ph.OriginalName)
}

func limit(s string, n int) string {
	if len(s) > n {
		return strings.ToValidUTF8(s[:n], "") // don't cut a character in half
	}
	return s
}

func selectedIDs(r *http.Request) []string {
	var ids []string
	for _, id := range r.PostForm["id"] {
		if store.ValidID(id) {
			ids = append(ids, id)
		}
	}
	return ids
}

type hidden struct{ Name, Value string }

func (s *Server) confirmDelete(w http.ResponseWriter, r *http.Request, action, cancel, heading, msg string, fields []hidden) {
	s.render(w, "confirm", http.StatusOK, struct {
		Page
		Action, Cancel, Heading, Message string
		Fields                           []hidden
	}{s.adminPage(r, "Confirm", ""), action, cancel, heading, msg, fields})
}

func (s *Server) photosAction(w http.ResponseWriter, r *http.Request) {
	ids := selectedIDs(r)
	if len(ids) == 0 {
		http.Redirect(w, r, backWith(r, "err-none", 0), http.StatusSeeOther)
		return
	}
	if len(ids) > maxSelection {
		http.Redirect(w, r, backWith(r, "err-many", 0), http.StatusSeeOther)
		return
	}
	n := strconv.Itoa(len(ids))
	switch r.PostFormValue("action") {
	case "add":
		a, err := s.db.AlbumBySlug(r.PostFormValue("album"))
		if err != nil {
			http.Redirect(w, r, "/admin/?msg=err-album", http.StatusSeeOther)
			return
		}
		if err := s.db.AddToAlbum(a.ID, ids); err != nil {
			s.fail(w, r, err)
			return
		}
		http.Redirect(w, r, "/admin/albums/"+a.Slug+"?msg=added&n="+n, http.StatusSeeOther)
	case "edit":
		s.bulkForm(w, r, ids, http.StatusOK, "")
	case "download":
		photos, err := s.db.PhotosByID(ids)
		if err != nil || len(photos) == 0 {
			s.notFound(w, r)
			return
		}
		s.writeZip(w, "photos.zip", photos)
	case "delete":
		if r.PostFormValue("confirm") != "1" {
			var f []hidden
			for _, id := range ids {
				f = append(f, hidden{"id", id})
			}
			f = append(f, hidden{"action", "delete"}, hidden{"back", safeNext(r.PostFormValue("back"))})
			s.confirmDelete(w, r, "/admin/photos", safeNext(r.PostFormValue("back")), "Delete "+countText(len(ids), "photo", "photos")+"?",
				"They will be removed from every album and deleted from the server. This cannot be undone.", f)
			return
		}
		if err := s.db.DeletePhotos(ids); err != nil {
			s.fail(w, r, err)
			return
		}
		for _, id := range ids {
			s.lib.Remove(id)
		}
		http.Redirect(w, r, backWith(r, "deleted", len(ids)), http.StatusSeeOther)
	default:
		http.Error(w, "unknown action", http.StatusBadRequest)
	}
}

func (s *Server) adminAlbums(w http.ResponseWriter, r *http.Request) {
	albums, err := s.db.Albums()
	if err != nil {
		s.fail(w, r, err)
		return
	}
	tiles, _ := s.albumCards(albums, "/admin/albums/", "")
	s.render(w, "albums", http.StatusOK, struct {
		Page
		CountText string
		Grid      *Grid
	}{s.adminPage(r, "Albums", "albums"), countText(len(albums), "album", "albums"), buildGrid(tiles, layout.Image, 0)})
}

func (s *Server) createAlbum(w http.ResponseWriter, r *http.Request) {
	a, err := s.db.CreateAlbum(limit(r.PostFormValue("title"), 120))
	if err != nil {
		http.Redirect(w, r, "/admin/albums?msg=err-title", http.StatusSeeOther)
		return
	}
	http.Redirect(w, r, "/admin/albums/"+a.Slug+"?msg=album-new", http.StatusSeeOther)
}

func (s *Server) editAlbum(w http.ResponseWriter, r *http.Request) {
	a, err := s.db.AlbumBySlug(r.PathValue("slug"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	photos, err := s.db.AlbumPhotos(a.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	var tiles []Tile
	for _, ph := range photos {
		tiles = append(tiles, photoTile("pick", ph, "/admin/p/"+ph.ID))
	}
	s.render(w, "album-edit", http.StatusOK, struct {
		Page
		Album     *store.Album
		CountText string
		Grid      *Grid
		Albums    []*store.Album
		InAlbum   bool
		Embeds    []embed
	}{s.adminPage(r, a.Title, "albums"), a, countText(len(photos), "photo", "photos"), buildGrid(tiles, layout.Gallery, 0), nil, true, s.albumEmbeds(a)})
}

func (s *Server) saveAlbum(w http.ResponseWriter, r *http.Request) {
	a, err := s.db.AlbumBySlug(r.PathValue("slug"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	if r.PostFormValue("action") == "delete" {
		if r.PostFormValue("confirm") != "1" {
			s.confirmDelete(w, r, "/admin/albums/"+a.Slug, "/admin/albums/"+a.Slug, "Delete the album “"+a.Title+"”?",
				"Its public page stops working. The photos stay in your library.", []hidden{{"action", "delete"}})
			return
		}
		if err := s.db.DeleteAlbum(a.ID); err != nil {
			s.fail(w, r, err)
			return
		}
		http.Redirect(w, r, "/admin/albums?msg=album-gone", http.StatusSeeOther)
		return
	}
	title := limit(strings.TrimSpace(r.PostFormValue("title")), 120)
	if title == "" {
		http.Redirect(w, r, "/admin/albums/"+a.Slug+"?msg=err-title", http.StatusSeeOther)
		return
	}
	if err := s.db.UpdateAlbum(a.ID, title, r.PostFormValue("download") == "1", ""); err != nil {
		s.fail(w, r, err)
		return
	}
	http.Redirect(w, r, "/admin/albums/"+a.Slug+"?msg=saved", http.StatusSeeOther)
}

func (s *Server) albumPhotosAction(w http.ResponseWriter, r *http.Request) {
	a, err := s.db.AlbumBySlug(r.PathValue("slug"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	back := "/admin/albums/" + a.Slug
	ids := selectedIDs(r)
	if len(ids) == 0 {
		http.Redirect(w, r, back+"?msg=err-none", http.StatusSeeOther)
		return
	}
	switch r.PostFormValue("action") {
	case "remove":
		if err := s.db.RemoveFromAlbum(a.ID, ids); err != nil {
			s.fail(w, r, err)
			return
		}
		http.Redirect(w, r, back+"?msg=removed&n="+strconv.Itoa(len(ids)), http.StatusSeeOther)
	case "cover":
		if len(ids) != 1 {
			http.Redirect(w, r, back+"?msg=err-cover", http.StatusSeeOther)
			return
		}
		if ok, _ := s.db.PhotoInAlbum(a.ID, ids[0]); !ok {
			http.Redirect(w, r, back+"?msg=err-cover", http.StatusSeeOther)
			return
		}
		if err := s.db.UpdateAlbum(a.ID, a.Title, a.Download, ids[0]); err != nil {
			s.fail(w, r, err)
			return
		}
		http.Redirect(w, r, back+"?msg=cover", http.StatusSeeOther)
	default:
		http.Error(w, "unknown action", http.StatusBadRequest)
	}
}

// ---------------------------------------------------------------- upload

func (s *Server) uploadForm(w http.ResponseWriter, r *http.Request) {
	albums, _ := s.db.Albums()
	s.render(w, "upload", http.StatusOK, struct {
		Page
		Albums []*store.Album
		MaxMB  int
	}{s.adminPage(r, "Upload", ""), albums, s.cfg.MaxUploadMB})
}

type uploadResult struct {
	Name  string `json:"name"`
	ID    string `json:"id,omitempty"`
	Dup   bool   `json:"duplicate,omitempty"`
	Error string `json:"error,omitempty"`
}

// upload streams a multipart form: csrf (or the X-CSRF-Token header), an optional
// album, then one or more files. Each file is processed as it arrives.
func (s *Server) upload(w http.ResponseWriter, r *http.Request) {
	csrf, _ := r.Context().Value(csrfKey{}).(string)
	ajax := r.Header.Get("X-Requested-With") == "XMLHttpRequest"
	maxFile := int64(s.cfg.MaxUploadMB) << 20
	r.Body = http.MaxBytesReader(w, r.Body, 64*maxFile)
	mr, err := r.MultipartReader()
	if err != nil {
		http.Error(w, "expected a multipart upload", http.StatusBadRequest)
		return
	}
	tokenOK := sameToken(r.Header.Get("X-CSRF-Token"), csrf)
	var album *store.Album
	var results []uploadResult
	var added []string
	for {
		part, err := mr.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			results = append(results, uploadResult{Error: "upload interrupted: " + err.Error()})
			break
		}
		switch part.FormName() {
		case "csrf":
			v, _ := io.ReadAll(io.LimitReader(part, 128))
			tokenOK = tokenOK || sameToken(string(v), csrf)
		case "album":
			v, _ := io.ReadAll(io.LimitReader(part, 200))
			if slug := string(v); slug != "" {
				album, _ = s.db.AlbumBySlug(slug)
			}
		case "files":
			if !tokenOK {
				http.Error(w, "form expired: reload the page and try again", http.StatusForbidden)
				return
			}
			if part.FileName() == "" {
				continue
			}
			res := s.ingestPart(part, maxFile)
			if res.ID != "" {
				added = append(added, res.ID)
			}
			results = append(results, res)
		}
		part.Close()
	}
	if album != nil && len(added) > 0 {
		if err := s.db.AddToAlbum(album.ID, added); err != nil {
			log.Printf("upload: add to album: %v", err)
		}
	}
	if ajax {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(results)
		return
	}
	dest := "/admin/"
	if album != nil {
		dest = "/admin/albums/" + album.Slug
	}
	http.Redirect(w, r, fmt.Sprintf("%s?msg=uploaded&n=%d", dest, len(added)), http.StatusSeeOther)
}

func (s *Server) ingestPart(part io.Reader, maxFile int64) uploadResult {
	name := ""
	if p, ok := part.(interface{ FileName() string }); ok {
		name = p.FileName()
	}
	res := uploadResult{Name: name}
	data, err := io.ReadAll(io.LimitReader(part, maxFile+1))
	if err != nil {
		res.Error = "could not read the file"
		return res
	}
	if int64(len(data)) > maxFile {
		res.Error = fmt.Sprintf("larger than %d MB", s.cfg.MaxUploadMB)
		return res
	}
	sum := sha256.Sum256(data)
	if dup, err := s.db.PhotoBySHA(hex.EncodeToString(sum[:])); err == nil {
		res.ID, res.Dup = dup.ID, true
		return res
	}
	ph, err := s.lib.Ingest(data, name, time.Now())
	if err != nil {
		res.Error = err.Error()
		return res
	}
	if err := s.db.InsertPhoto(ph); err != nil {
		s.lib.Remove(ph.ID)
		res.Error = "could not save the photo"
		log.Printf("upload: insert: %v", err)
		return res
	}
	res.ID = ph.ID
	return res
}

// ---------------------------------------------------------------- settings

func (s *Server) settings(w http.ResponseWriter, r *http.Request) {
	s.render(w, "settings", http.StatusOK, struct {
		Page
		PublicTags, PublicEmbed bool
	}{s.adminPage(r, "Settings", ""), s.publicTags(), s.flag("public_embed", true)})
}

func (s *Server) saveSettings(w http.ResponseWriter, r *http.Request) {
	owner := limit(strings.TrimSpace(r.PostFormValue("owner")), 120)
	if owner == "" {
		owner = "Reirista"
	}
	if err := s.db.SetSetting("owner", owner); err != nil {
		s.fail(w, r, err)
		return
	}
	s.db.SetSetting("bio", limit(strings.TrimSpace(r.PostFormValue("bio")), 200))
	if r.PostFormValue("visitors") == "1" { // the form has the visitor checkboxes
		for _, k := range []string{"public_tags", "public_embed"} {
			v := "0"
			if r.PostFormValue(k) == "1" {
				v = "1"
			}
			s.db.SetSetting(k, v)
		}
	}
	http.Redirect(w, r, "/admin/settings?msg=saved", http.StatusSeeOther)
}
