// Package store keeps photo metadata, albums, settings and sessions in SQLite.
// It uses modernc.org/sqlite (pure Go), so the binary needs no C libraries.
package store

import (
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"
	"math/big"
	"regexp"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

var ErrNotFound = errors.New("not found")

type Store struct{ db *sql.DB }

type Photo struct {
	ID           string
	OriginalName string
	Ext          string // "jpg"
	W, H         int
	Bytes        int64
	SHA256       string
	TakenAt      time.Time
	UploadedAt   time.Time
	Title        string
	Caption      string
	Rating       int
	Camera, Lens string
	Aperture     string
	Shutter      string
	Focal        string
	ISO          string
	WhiteBalance string
	Flash        string
	Author       string
	Copyright    string
}

func (p *Photo) AR() float64 {
	if p.H == 0 {
		return 1
	}
	return float64(p.W) / float64(p.H)
}

type Album struct {
	ID        int64
	Slug      string
	Title     string
	CoverID   string
	Download  bool
	CreatedAt time.Time
	Count     int // filled by list queries
}

const schema = `
PRAGMA journal_mode = WAL;
PRAGMA foreign_keys = ON;
CREATE TABLE IF NOT EXISTS photos (
  id TEXT PRIMARY KEY,
  original_name TEXT NOT NULL,
  ext TEXT NOT NULL,
  w INTEGER NOT NULL, h INTEGER NOT NULL,
  bytes INTEGER NOT NULL,
  sha256 TEXT NOT NULL UNIQUE,
  taken_at INTEGER NOT NULL,
  uploaded_at INTEGER NOT NULL,
  title TEXT NOT NULL DEFAULT '', caption TEXT NOT NULL DEFAULT '',
  rating INTEGER NOT NULL DEFAULT 0,
  camera TEXT NOT NULL DEFAULT '', lens TEXT NOT NULL DEFAULT '',
  aperture TEXT NOT NULL DEFAULT '', shutter TEXT NOT NULL DEFAULT '',
  focal TEXT NOT NULL DEFAULT '', iso TEXT NOT NULL DEFAULT '',
  white_balance TEXT NOT NULL DEFAULT '', flash TEXT NOT NULL DEFAULT '',
  author TEXT NOT NULL DEFAULT '', copyright TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS photos_taken ON photos(taken_at);
CREATE TABLE IF NOT EXISTS albums (
  id INTEGER PRIMARY KEY,
  slug TEXT NOT NULL UNIQUE,
  title TEXT NOT NULL,
  cover_id TEXT REFERENCES photos(id) ON DELETE SET NULL,
  download INTEGER NOT NULL DEFAULT 1,
  created_at INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS album_photos (
  album_id INTEGER NOT NULL REFERENCES albums(id) ON DELETE CASCADE,
  photo_id TEXT NOT NULL REFERENCES photos(id) ON DELETE CASCADE,
  position INTEGER NOT NULL,
  PRIMARY KEY (album_id, photo_id)
);
CREATE TABLE IF NOT EXISTS settings (key TEXT PRIMARY KEY, value TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS sessions (token TEXT PRIMARY KEY, csrf TEXT NOT NULL, expires INTEGER NOT NULL);
`

func Open(path string) (*Store, error) {
	db, err := sql.Open("sqlite", "file:"+path+"?_pragma=busy_timeout(5000)")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1) // SQLite: one writer; keeps WAL simple and avoids SQLITE_BUSY
	if _, err := db.Exec(schema); err != nil {
		db.Close()
		return nil, fmt.Errorf("schema: %w", err)
	}
	return &Store{db: db}, nil
}

func (s *Store) Close() error { return s.db.Close() }

// ---------------------------------------------------------------- ids

const idChars = "abcdefghijklmnopqrstuvwxyz0123456789"

// NewID returns a 12-character lowercase id, the same shape irista used.
func NewID() string {
	b := make([]byte, 12)
	for i := range b {
		n, _ := rand.Int(rand.Reader, big.NewInt(int64(len(idChars))))
		b[i] = idChars[n.Int64()]
	}
	return string(b)
}

var idRe = regexp.MustCompile(`^[a-z0-9]{12}$`)

func ValidID(id string) bool { return idRe.MatchString(id) }

var slugStrip = regexp.MustCompile(`[^a-z0-9]+`)

func Slugify(title string) string {
	s := slugStrip.ReplaceAllString(strings.ToLower(title), "-")
	s = strings.Trim(s, "-")
	if len(s) > 60 {
		s = strings.TrimRight(s[:60], "-")
	}
	if s == "" {
		s = "album"
	}
	return s
}

// ---------------------------------------------------------------- photos

const photoCols = `id, original_name, ext, w, h, bytes, sha256, taken_at, uploaded_at, title, caption, rating,
  camera, lens, aperture, shutter, focal, iso, white_balance, flash, author, copyright`

func scanPhoto(sc interface{ Scan(...any) error }) (*Photo, error) {
	var p Photo
	var taken, up int64
	err := sc.Scan(&p.ID, &p.OriginalName, &p.Ext, &p.W, &p.H, &p.Bytes, &p.SHA256, &taken, &up,
		&p.Title, &p.Caption, &p.Rating, &p.Camera, &p.Lens, &p.Aperture, &p.Shutter, &p.Focal,
		&p.ISO, &p.WhiteBalance, &p.Flash, &p.Author, &p.Copyright)
	if err != nil {
		return nil, err
	}
	p.TakenAt = time.Unix(taken, 0).UTC()
	p.UploadedAt = time.Unix(up, 0).UTC()
	return &p, nil
}

func (s *Store) InsertPhoto(p *Photo) error {
	_, err := s.db.Exec(`INSERT INTO photos (`+photoCols+`) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		p.ID, p.OriginalName, p.Ext, p.W, p.H, p.Bytes, p.SHA256, p.TakenAt.Unix(), p.UploadedAt.Unix(),
		p.Title, p.Caption, p.Rating, p.Camera, p.Lens, p.Aperture, p.Shutter, p.Focal, p.ISO,
		p.WhiteBalance, p.Flash, p.Author, p.Copyright)
	return err
}

// PhotoBySHA finds an existing upload of the same file (duplicate detection).
func (s *Store) PhotoBySHA(sum string) (*Photo, error) {
	return s.onePhoto(`SELECT `+photoCols+` FROM photos WHERE sha256 = ?`, sum)
}

func (s *Store) Photo(id string) (*Photo, error) {
	return s.onePhoto(`SELECT `+photoCols+` FROM photos WHERE id = ?`, id)
}

func (s *Store) onePhoto(q string, args ...any) (*Photo, error) {
	p, err := scanPhoto(s.db.QueryRow(q, args...))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return p, err
}

func (s *Store) photos(q string, args ...any) ([]*Photo, error) {
	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*Photo
	for rows.Next() {
		p, err := scanPhoto(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// Library returns photos newest-first by capture date, for the owner timeline.
func (s *Store) Library(limit, offset int) ([]*Photo, int, error) {
	var total int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM photos`).Scan(&total); err != nil {
		return nil, 0, err
	}
	ps, err := s.photos(`SELECT `+photoCols+` FROM photos ORDER BY taken_at DESC, id LIMIT ? OFFSET ?`, limit, offset)
	return ps, total, err
}

func (s *Store) UpdatePhotoText(id, title, caption string) error {
	_, err := s.db.Exec(`UPDATE photos SET title = ?, caption = ? WHERE id = ?`, title, caption, id)
	return err
}

func (s *Store) DeletePhotos(ids []string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, id := range ids {
		if _, err := tx.Exec(`DELETE FROM photos WHERE id = ?`, id); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// ---------------------------------------------------------------- albums

const albumCols = `a.id, a.slug, a.title, COALESCE(a.cover_id, ''), a.download, a.created_at,
  (SELECT COUNT(*) FROM album_photos ap WHERE ap.album_id = a.id)`

func scanAlbum(sc interface{ Scan(...any) error }) (*Album, error) {
	var a Album
	var created int64
	if err := sc.Scan(&a.ID, &a.Slug, &a.Title, &a.CoverID, &a.Download, &created, &a.Count); err != nil {
		return nil, err
	}
	a.CreatedAt = time.Unix(created, 0).UTC()
	return &a, nil
}

func (s *Store) Albums() ([]*Album, error) {
	rows, err := s.db.Query(`SELECT ` + albumCols + ` FROM albums a ORDER BY a.created_at DESC, a.id DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*Album
	for rows.Next() {
		a, err := scanAlbum(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

func (s *Store) AlbumBySlug(slug string) (*Album, error) {
	a, err := scanAlbum(s.db.QueryRow(`SELECT `+albumCols+` FROM albums a WHERE a.slug = ?`, slug))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return a, err
}

func (s *Store) CreateAlbum(title string) (*Album, error) {
	title = strings.TrimSpace(title)
	if title == "" {
		return nil, errors.New("album title is required")
	}
	base := Slugify(title)
	slug := base
	for i := 2; ; i++ {
		if _, err := s.AlbumBySlug(slug); errors.Is(err, ErrNotFound) {
			break
		}
		slug = fmt.Sprintf("%s-%d", base, i)
	}
	if _, err := s.db.Exec(`INSERT INTO albums (slug, title, download, created_at) VALUES (?, ?, 1, ?)`,
		slug, title, time.Now().Unix()); err != nil {
		return nil, err
	}
	return s.AlbumBySlug(slug)
}

func (s *Store) UpdateAlbum(id int64, title string, download bool, coverID string) error {
	var cover any
	if coverID != "" {
		cover = coverID
	}
	_, err := s.db.Exec(`UPDATE albums SET title = ?, download = ?, cover_id = COALESCE(?, cover_id) WHERE id = ?`,
		strings.TrimSpace(title), download, cover, id)
	return err
}

func (s *Store) DeleteAlbum(id int64) error {
	_, err := s.db.Exec(`DELETE FROM albums WHERE id = ?`, id)
	return err
}

// AlbumPhotos returns an album's photos in album order.
func (s *Store) AlbumPhotos(albumID int64) ([]*Photo, error) {
	return s.photos(`SELECT `+prefixed("p.", photoCols)+` FROM photos p
	  JOIN album_photos ap ON ap.photo_id = p.id WHERE ap.album_id = ? ORDER BY ap.position, p.taken_at`, albumID)
}

// AddToAlbum appends photos (skipping ones already there) and sets a cover if missing.
func (s *Store) AddToAlbum(albumID int64, ids []string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var pos int
	if err := tx.QueryRow(`SELECT COALESCE(MAX(position), 0) FROM album_photos WHERE album_id = ?`, albumID).Scan(&pos); err != nil {
		return err
	}
	for _, id := range ids {
		pos++
		if _, err := tx.Exec(`INSERT OR IGNORE INTO album_photos (album_id, photo_id, position) VALUES (?, ?, ?)`, albumID, id, pos); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(`UPDATE albums SET cover_id = (SELECT photo_id FROM album_photos WHERE album_id = ? ORDER BY position LIMIT 1)
	  WHERE id = ? AND cover_id IS NULL`, albumID, albumID); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) RemoveFromAlbum(albumID int64, ids []string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, id := range ids {
		if _, err := tx.Exec(`DELETE FROM album_photos WHERE album_id = ? AND photo_id = ?`, albumID, id); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(`UPDATE albums SET cover_id = (SELECT photo_id FROM album_photos WHERE album_id = ? ORDER BY position LIMIT 1)
	  WHERE id = ? AND (cover_id IS NULL OR cover_id NOT IN (SELECT photo_id FROM album_photos WHERE album_id = ?))`,
		albumID, albumID, albumID); err != nil {
		return err
	}
	return tx.Commit()
}

// PhotoInAlbum reports whether a photo is publicly visible through this album.
func (s *Store) PhotoInAlbum(albumID int64, photoID string) (bool, error) {
	var n int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM album_photos WHERE album_id = ? AND photo_id = ?`, albumID, photoID).Scan(&n)
	return n > 0, err
}

// PhotoIsPublic reports whether a photo is in any album (and so may be served publicly).
func (s *Store) PhotoIsPublic(photoID string) (bool, error) {
	var n int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM album_photos WHERE photo_id = ?`, photoID).Scan(&n)
	return n > 0, err
}

// CountPublicPhotos counts distinct photos that appear in at least one album.
func (s *Store) CountPublicPhotos() (int, error) {
	var n int
	err := s.db.QueryRow(`SELECT COUNT(DISTINCT photo_id) FROM album_photos`).Scan(&n)
	return n, err
}

func prefixed(p, cols string) string {
	parts := strings.Split(cols, ",")
	for i, c := range parts {
		parts[i] = p + strings.TrimSpace(c)
	}
	return strings.Join(parts, ", ")
}

// ---------------------------------------------------------------- settings

func (s *Store) Setting(key, def string) string {
	var v string
	if err := s.db.QueryRow(`SELECT value FROM settings WHERE key = ?`, key).Scan(&v); err != nil {
		return def
	}
	return v
}

func (s *Store) SetSetting(key, value string) error {
	_, err := s.db.Exec(`INSERT INTO settings (key, value) VALUES (?, ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value`, key, value)
	return err
}

// ---------------------------------------------------------------- sessions

func (s *Store) CreateSession(token, csrf string, expires time.Time) error {
	_, err := s.db.Exec(`INSERT INTO sessions (token, csrf, expires) VALUES (?, ?, ?)`, token, csrf, expires.Unix())
	return err
}

// Session returns the CSRF token for a live session.
func (s *Store) Session(token string) (string, error) {
	var csrf string
	err := s.db.QueryRow(`SELECT csrf FROM sessions WHERE token = ? AND expires > ?`, token, time.Now().Unix()).Scan(&csrf)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	return csrf, err
}

func (s *Store) DeleteSession(token string) error {
	_, err := s.db.Exec(`DELETE FROM sessions WHERE token = ? OR expires <= ?`, token, time.Now().Unix())
	return err
}
