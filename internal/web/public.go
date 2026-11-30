package web

import (
	"archive/zip"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"strconv"
	"strings"

	"reirista/internal/layout"
	"reirista/internal/store"
)

func (s *Server) abs(p string) string { return s.cfg.BaseURL + p }

// publicAlbums lists albums that have at least one photo.
func (s *Server) publicAlbums() ([]*store.Album, error) {
	all, err := s.db.Albums()
	if err != nil {
		return nil, err
	}
	var out []*store.Album
	for _, a := range all {
		if a.Count > 0 && a.CoverID != "" {
			out = append(out, a)
		}
	}
	return out, nil
}

func (s *Server) albumCards(albums []*store.Album, hrefPrefix, hrefSuffix string) ([]Tile, error) {
	var tiles []Tile
	for _, a := range albums {
		ar := 1.5
		if a.CoverID != "" {
			if c, err := s.db.Photo(a.CoverID); err == nil {
				ar = c.AR()
			}
		}
		t := newTile("card", ar)
		t.Href, t.Title, t.Sub = hrefPrefix+a.Slug+hrefSuffix, a.Title, countText(a.Count, "photo", "photos")
		if a.CoverID != "" {
			t.Img.Src = "/media/t/" + a.CoverID + ".jpg"
		} else {
			t.Img.Src = "data:image/gif;base64,R0lGODlhAQABAIAAAAAAAP///yH5BAEAAAAALAAAAAABAAEAAAIBRAA7"
		}
		t.Img.Alt = a.Title
		tiles = append(tiles, t)
	}
	return tiles, nil
}

func (s *Server) home(w http.ResponseWriter, r *http.Request) {
	albums, err := s.publicAlbums()
	if err != nil {
		s.fail(w, r, err)
		return
	}
	tiles, _ := s.albumCards(albums, "/a/", "/")
	n, _ := s.db.CountPublicPhotos()
	p := s.page(r, s.db.Setting("owner", "Reirista"))
	p.Desc = p.Bio
	if len(albums) > 0 {
		p.OGImage = s.abs("/media/l/" + albums[0].CoverID + ".jpg")
	}
	s.render(w, "home", http.StatusOK, struct {
		Page
		AlbumCount, PhotoCount string
		Grid                   *Grid
	}{p, countText(len(albums), "album", "albums"), countText(n, "photo", "photos"), buildGrid(tiles, layout.Gallery, 0)})
}

func pageNum(r *http.Request) int {
	n, err := strconv.Atoi(r.URL.Query().Get("page"))
	if err != nil || n < 1 || n > 100000 {
		return 1
	}
	return n
}

type showData struct {
	Title  string      `json:"title"`
	Date   string      `json:"date"`
	Photos []showPhoto `json:"photos"`
}
type showPhoto struct {
	Src string `json:"src"`
}

func (s *Server) album(w http.ResponseWriter, r *http.Request) {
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
	pg := pageNum(r)
	from := (pg - 1) * pageSize
	if from > len(photos) {
		from = len(photos)
	}
	to := from + pageSize
	if to > len(photos) {
		to = len(photos)
	}
	var tiles []Tile
	for _, ph := range photos[from:to] {
		tiles = append(tiles, photoTile("photo", ph, "/a/"+a.Slug+"/"+ph.ID))
	}
	next := ""
	if to < len(photos) {
		next = fmt.Sprintf("/a/%s/?page=%d", a.Slug, pg+1)
	}
	show := showData{Title: a.Title, Date: dateRange(photos)}
	for _, ph := range photos {
		show.Photos = append(show.Photos, showPhoto{"/media/l/" + ph.ID + ".jpg"})
	}
	p := s.page(r, a.Title)
	p.Desc = "By " + p.Owner
	if a.CoverID != "" {
		p.OGImage = s.abs("/media/l/" + a.CoverID + ".jpg")
	}
	var embeds []embed
	if s.flag("public_embed", true) {
		embeds = s.albumEmbeds(a)
	}
	s.render(w, "album", http.StatusOK, struct {
		Page
		Album            *store.Album
		Count            int
		Range, CountText string
		Grid             *Grid
		Next             string
		Show             showData
		Embeds           []embed
	}{p, a, len(photos), dateRange(photos), countText(len(photos), "photo", "photos"),
		buildGrid(tiles, layout.Gallery, 0), next, show, embeds})
}

type photoView struct {
	Page
	Photo                *store.Photo
	Large, Alt, Back     string
	Prev, Next           string
	PrevLarge, NextLarge string
	Download             string
	Edit                 string
	Taken, Size          string
	Exif                 [][]exifCell
	Tags                 []string
	TagBase              string // page that lists photos by tag
	Embeds               []embed
	EmbedNote            string
}

func newPhotoView(p Page, ph *store.Photo, list []*store.Photo, base, suffix, back string) photoView {
	v := photoView{Page: p, Photo: ph, Large: "/media/l/" + ph.ID + ".jpg", Alt: ph.Title, Back: back,
		Taken: fmtTaken(ph.TakenAt), Size: fmtBytes(ph.Bytes), Exif: exifRows(ph)}
	for i, q := range list {
		if q.ID != ph.ID {
			continue
		}
		if i > 0 {
			v.Prev, v.PrevLarge = base+list[i-1].ID+suffix, "/media/l/"+list[i-1].ID+".jpg"
		}
		if i < len(list)-1 {
			v.Next, v.NextLarge = base+list[i+1].ID+suffix, "/media/l/"+list[i+1].ID+".jpg"
		}
		if ph.Title == "" {
			v.Title = fmt.Sprintf("Photo %d of %d – %s", i+1, len(list), p.Title)
		}
		break
	}
	return v
}

func (s *Server) photo(w http.ResponseWriter, r *http.Request) {
	a, err := s.db.AlbumBySlug(r.PathValue("slug"))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	id := r.PathValue("id")
	if !store.ValidID(id) {
		s.notFound(w, r)
		return
	}
	photos, err := s.db.AlbumPhotos(a.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	var ph *store.Photo
	for _, q := range photos {
		if q.ID == id {
			ph = q
		}
	}
	if ph == nil {
		s.notFound(w, r)
		return
	}
	title := a.Title
	if ph.Title != "" {
		title = ph.Title + " – " + a.Title
	}
	p := s.page(r, title)
	p.Title = a.Title
	p.Desc, p.OGImage = "By "+p.Owner, s.abs("/media/l/"+ph.ID+".jpg")
	v := newPhotoView(p, ph, photos, "/a/"+a.Slug+"/", "", "/a/"+a.Slug+"/")
	if ph.Title != "" {
		v.Title = title
	}
	if a.Download {
		v.Download = "/a/" + a.Slug + "/" + ph.ID + "/original"
	}
	s.publicExtras(&v, a)
	s.render(w, "photo", http.StatusOK, v)
}

func (s *Server) licensePage(w http.ResponseWriter, r *http.Request) {
	s.render(w, "license", http.StatusOK, struct {
		Page
		License string
	}{s.page(r, "Source code – Reirista"), s.license})
}

// ---------------------------------------------------------------- files

func (s *Server) media(w http.ResponseWriter, r *http.Request) {
	size, file := r.PathValue("size"), r.PathValue("file")
	id := strings.TrimSuffix(file, ".jpg")
	if (size != "t" && size != "l") || !strings.HasSuffix(file, ".jpg") || !store.ValidID(id) {
		http.NotFound(w, r)
		return
	}
	_, authed := s.session(r)
	if !authed {
		if ok, err := s.db.PhotoIsPublic(id); err != nil || !ok {
			http.NotFound(w, r) // unpublished photos are not served to visitors
			return
		}
		w.Header().Set("Cache-Control", "public, max-age=604800")
	} else {
		w.Header().Set("Cache-Control", "private, max-age=604800")
	}
	serveFile(w, r, s.lib.DerivedPath(size, id), "")
}

func serveFile(w http.ResponseWriter, r *http.Request, p, downloadName string) {
	f, err := os.Open(p)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "image/jpeg")
	if downloadName != "" {
		w.Header().Set("Content-Disposition", contentDisposition(downloadName))
	}
	http.ServeContent(w, r, path.Base(p), st.ModTime(), f)
}

func contentDisposition(name string) string {
	safe := strings.Map(func(r rune) rune {
		if r < 32 || r == '"' || r == '\\' || r > 126 {
			return '_'
		}
		return r
	}, name)
	return fmt.Sprintf(`attachment; filename="%s"`, safe)
}

func (s *Server) albumOriginal(w http.ResponseWriter, r *http.Request) {
	a, err := s.db.AlbumBySlug(r.PathValue("slug"))
	id := r.PathValue("id")
	if err != nil || !a.Download || !store.ValidID(id) {
		s.notFound(w, r)
		return
	}
	if ok, err := s.db.PhotoInAlbum(a.ID, id); err != nil || !ok {
		s.notFound(w, r)
		return
	}
	ph, err := s.db.Photo(id)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	serveFile(w, r, s.lib.OriginalPath(id), ph.OriginalName)
}

func (s *Server) albumZip(w http.ResponseWriter, r *http.Request) {
	a, err := s.db.AlbumBySlug(r.PathValue("slug"))
	if err != nil || !a.Download {
		s.notFound(w, r)
		return
	}
	photos, err := s.db.AlbumPhotos(a.ID)
	if err != nil || len(photos) == 0 {
		s.notFound(w, r)
		return
	}
	s.writeZip(w, a.Slug+".zip", photos)
}

func (s *Server) writeZip(w http.ResponseWriter, name string, photos []*store.Photo) {
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", contentDisposition(name))
	zw := zip.NewWriter(w)
	used := map[string]int{}
	for _, ph := range photos {
		name := ph.OriginalName
		if n := used[strings.ToLower(name)]; n > 0 {
			ext := path.Ext(name)
			name = fmt.Sprintf("%s-%d%s", strings.TrimSuffix(name, ext), n+1, ext)
		}
		used[strings.ToLower(ph.OriginalName)]++
		f, err := os.Open(s.lib.OriginalPath(ph.ID))
		if err != nil {
			continue
		}
		// JPEGs don't compress further: store them, so the zip streams at disk speed.
		hw, err := zw.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Store, Modified: ph.TakenAt})
		if err == nil {
			io.Copy(hw, f)
		}
		f.Close()
		if err != nil {
			break
		}
	}
	zw.Close()
}
