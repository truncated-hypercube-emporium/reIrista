package store

import (
	"database/sql"
	"database/sql/driver"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"modernc.org/sqlite"
)

// SQLite's own LIKE and lower() only fold ASCII; rfold handles every script (É, Ø, Ж).
func init() {
	sqlite.MustRegisterDeterministicScalarFunction("rfold", 1,
		func(_ *sqlite.FunctionContext, args []driver.Value) (driver.Value, error) {
			switch v := args[0].(type) {
			case string:
				return strings.ToLower(v), nil
			case []byte:
				return strings.ToLower(string(v)), nil
			}
			return "", nil
		})
}

const tagSchema = `
CREATE TABLE IF NOT EXISTS tags (id INTEGER PRIMARY KEY, name TEXT NOT NULL, fold TEXT NOT NULL UNIQUE);
CREATE TABLE IF NOT EXISTS photo_tags (
  photo_id TEXT NOT NULL REFERENCES photos(id) ON DELETE CASCADE,
  tag_id INTEGER NOT NULL REFERENCES tags(id) ON DELETE CASCADE,
  PRIMARY KEY (photo_id, tag_id)
);
CREATE INDEX IF NOT EXISTS photo_tags_tag ON photo_tags(tag_id);
`

// Filter selects photos. The zero value matches everything.
type Filter struct {
	Text         string // every word must match somewhere
	Camera, Lens string // exact
	Tag          string
	MinRating    int
	From, To     time.Time // capture days, both inclusive; zero = open
	Public       bool      // only photos in an album
	Tags         bool      // Text and Tag may match tags (always for the owner)
}

func likeEscape(s string) string {
	return "%" + strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(strings.ToLower(s)) + "%"
}

const maxWords = 10

func (f Filter) where() (string, []any) {
	conds, args := []string{"1"}, []any{}
	add := func(c string, a ...any) { conds, args = append(conds, c), append(args, a...) }
	words := strings.Fields(f.Text)
	if len(words) > maxWords {
		words = words[:maxWords]
	}
	for _, w := range words {
		cols := []string{"p.title", "p.caption", "p.camera", "p.lens"}
		if !f.Public {
			cols = append(cols, "p.original_name", "p.author")
		}
		var or []string
		pat := likeEscape(w)
		n := 0
		for _, c := range cols {
			or = append(or, "rfold("+c+") LIKE ? ESCAPE '\\'")
			n++
		}
		or = append(or, `EXISTS (SELECT 1 FROM album_photos ap JOIN albums al ON al.id = ap.album_id
		  WHERE ap.photo_id = p.id AND rfold(al.title) LIKE ? ESCAPE '\')`)
		n++
		if f.Tags {
			or = append(or, `EXISTS (SELECT 1 FROM photo_tags pt JOIN tags t ON t.id = pt.tag_id
			  WHERE pt.photo_id = p.id AND t.fold LIKE ? ESCAPE '\')`)
			n++
		}
		var a []any
		for i := 0; i < n; i++ {
			a = append(a, pat)
		}
		add("("+strings.Join(or, " OR ")+")", a...)
	}
	if f.Camera != "" {
		add("p.camera = ?", f.Camera)
	}
	if f.Lens != "" {
		add("p.lens = ?", f.Lens)
	}
	if f.Tag != "" && f.Tags {
		add("EXISTS (SELECT 1 FROM photo_tags pt JOIN tags t ON t.id = pt.tag_id WHERE pt.photo_id = p.id AND t.fold = ?)",
			strings.ToLower(f.Tag))
	}
	if f.MinRating > 0 {
		add("p.rating >= ?", f.MinRating)
	}
	if !f.From.IsZero() {
		add("p.taken_at >= ?", f.From.Unix())
	}
	if !f.To.IsZero() {
		add("p.taken_at < ?", f.To.AddDate(0, 0, 1).Unix())
	}
	if f.Public {
		add("EXISTS (SELECT 1 FROM album_photos ap WHERE ap.photo_id = p.id)")
	}
	return strings.Join(conds, " AND "), args
}

// Search returns matching photos newest first by capture date, and how many match in all.
func (s *Store) Search(f Filter, limit, offset int) ([]*Photo, int, error) {
	where, args := f.where()
	var total int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM photos p WHERE `+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	ps, err := s.photos(`SELECT `+prefixed("p.", photoCols)+` FROM photos p WHERE `+where+
		` ORDER BY p.taken_at DESC, p.id LIMIT ? OFFSET ?`, append(args, limit, offset)...)
	return ps, total, err
}

// PhotosByID returns the photos that exist, newest first.
func (s *Store) PhotosByID(ids []string) ([]*Photo, error) {
	var out []*Photo
	for len(ids) > 0 {
		n := min(len(ids), 500)
		args := make([]any, n)
		for i, id := range ids[:n] {
			args[i] = id
		}
		ps, err := s.photos(`SELECT `+photoCols+` FROM photos WHERE id IN (?`+strings.Repeat(",?", n-1)+
			`) ORDER BY taken_at DESC, id`, args...)
		if err != nil {
			return nil, err
		}
		out, ids = append(out, ps...), ids[n:]
	}
	return out, nil
}

// Facet is one value to filter by and how many photos have it.
type Facet struct {
	Value string
	Count int
}

func (s *Store) facets(q string, args ...any) ([]Facet, error) {
	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Facet
	for rows.Next() {
		var f Facet
		if err := rows.Scan(&f.Value, &f.Count); err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

// Facets lists the cameras, lenses and tags in use (only on published photos if public).
func (s *Store) Facets(public bool) (cameras, lenses, tags []Facet, err error) {
	cond := ""
	if public {
		cond = " AND EXISTS (SELECT 1 FROM album_photos ap WHERE ap.photo_id = p.id)"
	}
	if cameras, err = s.facets(`SELECT p.camera, COUNT(*) FROM photos p WHERE p.camera <> ''` + cond +
		` GROUP BY p.camera ORDER BY p.camera`); err != nil {
		return
	}
	if lenses, err = s.facets(`SELECT p.lens, COUNT(*) FROM photos p WHERE p.lens <> ''` + cond +
		` GROUP BY p.lens ORDER BY p.lens`); err != nil {
		return
	}
	tags, err = s.facets(`SELECT t.name, COUNT(*) FROM tags t JOIN photo_tags pt ON pt.tag_id = t.id
	  JOIN photos p ON p.id = pt.photo_id WHERE 1` + cond + ` GROUP BY t.id ORDER BY t.fold`)
	return
}

// PublicAlbumOf returns the newest album a photo is in. With download set, only albums
// that allow downloads count.
func (s *Store) PublicAlbumOf(photoID string, download bool) (*Album, error) {
	a, err := scanAlbum(s.db.QueryRow(`SELECT `+albumCols+` FROM albums a JOIN album_photos x ON x.album_id = a.id
	  WHERE x.photo_id = ? AND (a.download OR NOT ?) ORDER BY a.created_at DESC, a.id DESC LIMIT 1`, photoID, download))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return a, err
}

// ---------------------------------------------------------------- tags

const (
	maxTagLen  = 50 // characters
	maxTagsPer = 50 // per form submission
)

// ParseTags splits a comma-separated list, tidying spaces and dropping repeats.
func ParseTags(list string) []string {
	var out []string
	seen := map[string]bool{}
	for _, t := range strings.FieldsFunc(list, func(r rune) bool { return r == ',' || r == '\n' || r == ';' }) {
		t = strings.Join(strings.Fields(t), " ")
		if utf8.RuneCountInString(t) > maxTagLen {
			t = strings.TrimSpace(string([]rune(t)[:maxTagLen]))
		}
		if k := strings.ToLower(t); t != "" && !seen[k] && len(out) < maxTagsPer {
			seen[k] = true
			out = append(out, t)
		}
	}
	return out
}

func (s *Store) PhotoTags(id string) ([]string, error) {
	fs, err := s.TagsOn([]string{id})
	var out []string
	for _, f := range fs {
		out = append(out, f.Value)
	}
	return out, err
}

// TagsOn lists the tags on any of the photos, with how many of them have each.
func (s *Store) TagsOn(ids []string) ([]Facet, error) {
	counts := map[string]int{}
	var order []string
	for len(ids) > 0 {
		n := min(len(ids), 500)
		args := make([]any, n)
		for i, id := range ids[:n] {
			args[i] = id
		}
		fs, err := s.facets(`SELECT t.name, COUNT(*) FROM tags t JOIN photo_tags pt ON pt.tag_id = t.id
		  WHERE pt.photo_id IN (?`+strings.Repeat(",?", n-1)+`) GROUP BY t.id ORDER BY t.fold`, args...)
		if err != nil {
			return nil, err
		}
		for _, f := range fs {
			if counts[f.Value] == 0 {
				order = append(order, f.Value)
			}
			counts[f.Value] += f.Count
		}
		ids = ids[n:]
	}
	var out []Facet
	for _, v := range order {
		out = append(out, Facet{v, counts[v]})
	}
	return out, nil
}

func addTags(tx *sql.Tx, id string, tags []string) error {
	for _, t := range tags {
		if _, err := tx.Exec(`INSERT INTO tags (name, fold) VALUES (?, ?) ON CONFLICT(fold) DO NOTHING`, t, strings.ToLower(t)); err != nil {
			return err
		}
		if _, err := tx.Exec(`INSERT OR IGNORE INTO photo_tags (photo_id, tag_id) SELECT ?, id FROM tags WHERE fold = ?`, id, strings.ToLower(t)); err != nil {
			return err
		}
	}
	return nil
}

func dropUnusedTags(tx *sql.Tx) error {
	_, err := tx.Exec(`DELETE FROM tags WHERE id NOT IN (SELECT tag_id FROM photo_tags)`)
	return err
}

// ---------------------------------------------------------------- editing

// Edit describes changes to one or more photos; nil and empty fields change nothing.
type Edit struct {
	Title, Caption, Author, Copyright *string
	Rating                            *int
	SetTags                           *[]string // replaces all tags
	AddTags, RemoveTags               []string
	Day                               *time.Time // new capture day; each photo keeps its time unless Clock is set
	Clock                             *time.Duration
	Shift                             time.Duration // move the capture time
	AlbumID                           int64         // also add to this album
}

// EditPhotos applies an edit to every photo, all or nothing, and returns how many exist.
func (s *Store) EditPhotos(ids []string, e Edit) (int, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	n := 0
	for _, id := range ids {
		var taken int64
		err := tx.QueryRow(`SELECT taken_at FROM photos WHERE id = ?`, id).Scan(&taken)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return 0, err
		}
		n++
		var set []string
		var args []any
		col := func(c string, v any) { set, args = append(set, c+" = ?"), append(args, v) }
		for c, v := range map[string]*string{"title": e.Title, "caption": e.Caption, "author": e.Author, "copyright": e.Copyright} {
			if v != nil {
				col(c, *v)
			}
		}
		if e.Rating != nil {
			col("rating", *e.Rating)
		}
		t := time.Unix(taken, 0).UTC()
		if e.Day != nil {
			clock := t.Sub(time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC))
			if e.Clock != nil {
				clock = *e.Clock
			}
			t = e.Day.Add(clock)
		}
		if t = t.Add(e.Shift); t.Unix() != taken {
			col("taken_at", t.Unix())
		}
		if len(set) > 0 {
			if _, err := tx.Exec(`UPDATE photos SET `+strings.Join(set, ", ")+` WHERE id = ?`, append(args, id)...); err != nil {
				return 0, err
			}
		}
		if e.SetTags != nil {
			if _, err := tx.Exec(`DELETE FROM photo_tags WHERE photo_id = ?`, id); err != nil {
				return 0, err
			}
			if err := addTags(tx, id, *e.SetTags); err != nil {
				return 0, err
			}
		}
		for _, tag := range e.RemoveTags {
			if _, err := tx.Exec(`DELETE FROM photo_tags WHERE photo_id = ? AND tag_id = (SELECT id FROM tags WHERE fold = ?)`,
				id, strings.ToLower(tag)); err != nil {
				return 0, err
			}
		}
		if err := addTags(tx, id, e.AddTags); err != nil {
			return 0, err
		}
		if e.AlbumID != 0 {
			if err := addToAlbum(tx, e.AlbumID, []string{id}); err != nil {
				return 0, err
			}
		}
	}
	if err := dropUnusedTags(tx); err != nil {
		return 0, err
	}
	return n, tx.Commit()
}
