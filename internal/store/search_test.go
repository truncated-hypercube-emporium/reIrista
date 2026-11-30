package store

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func testStore(t *testing.T) *Store {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "r.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func day(s string) time.Time {
	t, err := time.Parse("2006-01-02", s)
	if err != nil {
		panic(err)
	}
	return t
}

func add(t *testing.T, s *Store, n int, p Photo) string {
	t.Helper()
	p.ID, p.Ext, p.W, p.H, p.SHA256 = fmt.Sprintf("photo%07d", n), "jpg", 3, 2, fmt.Sprint(n)
	if p.TakenAt.IsZero() {
		p.TakenAt = day("2020-01-01")
	}
	if err := s.InsertPhoto(&p); err != nil {
		t.Fatal(err)
	}
	return p.ID
}

func TestSearch(t *testing.T) {
	s := testStore(t)
	a := add(t, s, 1, Photo{Title: "Élan 100% vert", Camera: "Canon EOS 80D", Lens: "EF50mm f/1.8 STM", Rating: 5, TakenAt: day("2019-05-04").Add(23*time.Hour + 59*time.Minute)})
	b := add(t, s, 2, Photo{Title: "Harbour_1", Caption: "boats at dawn", Camera: "Canon EOS 80D", Rating: 3, TakenAt: day("2019-05-05")})
	c := add(t, s, 3, Photo{OriginalName: "IMG_0042.JPG", Author: "Alex", Camera: "Canon EOS R", TakenAt: day("2021-12-31")})
	if _, err := s.EditPhotos([]string{a, c}, Edit{AddTags: []string{"Forêt", "Walk"}}); err != nil {
		t.Fatal(err)
	}
	al, _ := s.CreateAlbum("Coast path")
	s.AddToAlbum(al.ID, []string{b})
	for _, tc := range []struct {
		name string
		f    Filter
		want []string
	}{
		{"everything, newest first", Filter{}, []string{c, b, a}},
		{"other-script case", Filter{Text: "éLAN"}, []string{a}},
		{"percent is literal", Filter{Text: "100%"}, []string{a}},
		{"percent alone", Filter{Text: "%"}, []string{a}},
		{"underscore is literal", Filter{Text: "r_1"}, []string{b}},
		{"quote and backslash", Filter{Text: `' OR 1=1 -- \`}, nil},
		{"all words, any field", Filter{Text: "boats 80d"}, []string{b}},
		{"one word missing", Filter{Text: "boats eos-r"}, nil},
		{"album title", Filter{Text: "coast"}, []string{b}},
		{"tag text", Filter{Text: "forêt", Tags: true}, []string{c, a}},
		{"tag text, tags private", Filter{Text: "forêt"}, nil},
		{"tag", Filter{Tag: "WALK", Tags: true}, []string{c, a}},
		{"tag + camera", Filter{Tag: "walk", Tags: true, Camera: "Canon EOS R"}, []string{c}},
		{"camera is exact", Filter{Camera: "Canon EOS"}, nil},
		{"lens", Filter{Lens: "EF50mm f/1.8 STM"}, []string{a}},
		{"rating", Filter{MinRating: 3}, []string{b, a}},
		{"to includes the whole day", Filter{To: day("2019-05-04")}, []string{a}},
		{"from is inclusive", Filter{From: day("2019-05-05")}, []string{c, b}},
		{"one day", Filter{From: day("2019-05-05"), To: day("2019-05-05")}, []string{b}},
		{"owner finds file names", Filter{Text: "img_0042"}, []string{c}},
		{"published only", Filter{Public: true}, []string{b}},
		{"visitors can't search file names", Filter{Public: true, Text: "img_0042"}, nil},
	} {
		ps, total, err := s.Search(tc.f, 10, 0)
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		var got []string
		for _, p := range ps {
			got = append(got, p.ID)
		}
		if strings.Join(got, " ") != strings.Join(tc.want, " ") || total != len(tc.want) {
			t.Errorf("%s: got %v (total %d), want %v", tc.name, got, total, tc.want)
		}
	}
	if ps, total, _ := s.Search(Filter{}, 1, 1); len(ps) != 1 || ps[0].ID != b || total != 3 {
		t.Error("paging")
	}
	cams, lenses, tags, err := s.Facets(false)
	if err != nil || fmt.Sprint(cams, lenses, tags) != "[{Canon EOS 80D 2} {Canon EOS R 1}] [{EF50mm f/1.8 STM 1}] [{Forêt 2} {Walk 2}]" {
		t.Errorf("owner facets: %v %v %v %v", cams, lenses, tags, err)
	}
	if cams, lenses, tags, _ = s.Facets(true); fmt.Sprint(cams, lenses, tags) != "[{Canon EOS 80D 1}] [] []" {
		t.Errorf("visitor facets leak unpublished photos: %v %v %v", cams, lenses, tags)
	}
}

func TestEditPhotos(t *testing.T) {
	s := testStore(t)
	a := add(t, s, 1, Photo{Title: "A", Caption: "keep", TakenAt: day("2019-05-04").Add(14*time.Hour + 30*time.Minute)})
	b := add(t, s, 2, Photo{Title: "B", TakenAt: day("2019-05-06").Add(8 * time.Hour)})
	al, _ := s.CreateAlbum("X")
	title, four, d := "New", 4, day("2018-01-02")
	n, err := s.EditPhotos([]string{a, "doesnotexist", b}, Edit{Title: &title, Rating: &four, AddTags: []string{"One", "two"}, Day: &d, AlbumID: al.ID})
	if err != nil || n != 2 {
		t.Fatal(n, err)
	}
	p, _ := s.Photo(a)
	if p.Title != "New" || p.Caption != "keep" || p.Rating != 4 || !p.TakenAt.Equal(d.Add(14*time.Hour+30*time.Minute)) {
		t.Fatalf("set day should keep the time of day and other fields: %+v", p)
	}
	if ok, _ := s.PhotoInAlbum(al.ID, b); !ok {
		t.Error("album")
	}
	clock := 9 * time.Hour
	s.EditPhotos([]string{a}, Edit{Day: &d, Clock: &clock, Shift: -25 * time.Hour, RemoveTags: []string{"ONE"}, AddTags: []string{"TWO", "three"}})
	if p, _ = s.Photo(a); !p.TakenAt.Equal(day("2018-01-01").Add(8 * time.Hour)) {
		t.Error("clock and shift:", p.TakenAt)
	}
	if tags, _ := s.PhotoTags(a); strings.Join(tags, ",") != "three,two" {
		t.Error("tags are case-insensitive:", tags)
	}
	set := []string{"solo"}
	s.EditPhotos([]string{a, b}, Edit{SetTags: &set})
	if _, _, tags, _ := s.Facets(false); fmt.Sprint(tags) != "[{solo 2}]" {
		t.Error("unused tags should go:", tags)
	}
	s.DeletePhotos([]string{a, b})
	var left int
	s.db.QueryRow(`SELECT (SELECT COUNT(*) FROM tags) + (SELECT COUNT(*) FROM photo_tags)`).Scan(&left)
	if left != 0 {
		t.Error("deleting photos left tags behind:", left)
	}
}

func TestParseTags(t *testing.T) {
	got := ParseTags(" snow ,SNOW,, black  &  white;a\nb, " + strings.Repeat("é", 80))
	if strings.Join(got, "|") != "snow|black & white|a|b|"+strings.Repeat("é", 50) {
		t.Error(got)
	}
}

// A database from before tags existed opens and keeps its photos.
func TestUpgrade(t *testing.T) {
	path := filepath.Join(t.TempDir(), "r.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	id := add(t, s, 1, Photo{Title: "Old"})
	s.db.Exec(`DROP TABLE photo_tags; DROP TABLE tags`)
	s.Close()
	if s, err = Open(path); err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err := s.EditPhotos([]string{id}, Edit{AddTags: []string{"new"}}); err != nil {
		t.Fatal(err)
	}
	if ps, n, _ := s.Search(Filter{Tag: "new", Tags: true}, 5, 0); n != 1 || ps[0].Title != "Old" {
		t.Error("upgrade lost data")
	}
}
