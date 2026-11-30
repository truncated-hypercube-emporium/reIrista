package web

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"html/template"
	"io/fs"
	"strings"
	"time"

	"reirista/internal/layout"
	"reirista/internal/store"
)

var months = [...]string{"January", "February", "March", "April", "May", "June", "July",
	"August", "September", "October", "November", "December"}

func fmtDay(t time.Time) string {
	return fmt.Sprintf("%d %s %d", t.Day(), months[t.Month()-1], t.Year())
}

func fmtTaken(t time.Time) string { return fmtDay(t) + t.Format(", 15:04") }

// dateRange follows irista's dateRange filter: 12 – 18 September 2015, 28 Apr – 3 May 2015.
func dateRange(ps []*store.Photo) string {
	if len(ps) == 0 {
		return ""
	}
	a, b := ps[0].TakenAt, ps[0].TakenAt
	for _, p := range ps {
		if p.TakenAt.Before(a) {
			a = p.TakenAt
		}
		if p.TakenAt.After(b) {
			b = p.TakenAt
		}
	}
	short := func(m time.Month) string { return months[m-1][:3] }
	switch {
	case a.Year() == b.Year() && a.YearDay() == b.YearDay():
		return fmtDay(a)
	case a.Year() == b.Year() && a.Month() == b.Month():
		return fmt.Sprintf("%d – %d %s %d", a.Day(), b.Day(), months[a.Month()-1], a.Year())
	case a.Year() == b.Year():
		return fmt.Sprintf("%d %s – %d %s %d", a.Day(), short(a.Month()), b.Day(), short(b.Month()), a.Year())
	}
	return fmt.Sprintf("%d %s %d – %d %s %d", a.Day(), short(a.Month()), a.Year(), b.Day(), short(b.Month()), b.Year())
}

func countText(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}

func fmtBytes(n int64) string {
	switch {
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%d KB", n/(1<<10))
	}
	return fmt.Sprintf("%d B", n)
}

// ---------------------------------------------------------------- grid

type Img struct {
	Src, Alt string
	Pad      template.CSS
	Eager    bool
}

type Tile struct {
	Kind     string // photo | card | pick
	ID       string
	Href     string
	Title    string
	Sub      string
	AR       string
	Style    template.CSS
	Img      Img
	Panorama bool
	ar       float64
}

type GridRow struct {
	Single bool
	Tiles  []Tile
	Spacer template.CSS
}

type Grid struct {
	Mode string
	Rows []GridRow
}

// eagerTiles load immediately; later tiles load lazily, 500px ahead of the viewport.
const eagerTiles = 12

func htmlEscape(s string) string { return template.HTMLEscapeString(s) }

func flexCSS(pct float64) template.CSS {
	return template.CSS(fmt.Sprintf("width:%.3f%%;-webkit-box-flex:%.4f;-webkit-flex:%.4f 1 0px;-ms-flex:%.4f 1 0px;flex:%.4f 1 0px",
		pct, pct, pct, pct, pct))
}

func newTile(kind string, ar float64) Tile {
	if ar <= 0 {
		ar = 1
	}
	return Tile{Kind: kind, ar: ar, AR: fmt.Sprintf("%.4f", ar), Panorama: ar > layout.Panorama,
		Img: Img{Pad: template.CSS(fmt.Sprintf("%.4f%%", 100/ar))}}
}

// buildGrid lays tiles out with irista's algorithm at the server width. The flex
// grow values are percentages so each row's values sum to 100 (a sum under 1
// would leave part of the row empty).
func buildGrid(tiles []Tile, mode layout.Mode, eagerFrom int) *Grid {
	if len(tiles) == 0 {
		return nil
	}
	ars := make([]float64, len(tiles))
	for i, t := range tiles {
		ars[i] = t.ar
	}
	w := layout.ServerWidth
	inner := float64(w - 2*layout.Margin(w))
	g := &Grid{}
	if mode != layout.Gallery {
		g.Mode = string(mode)
	}
	for _, r := range layout.Rows(ars, w, mode) {
		row := GridRow{Single: r.Single}
		for j := r.Start; j < r.Start+r.Count; j++ {
			t := tiles[j]
			t.Img.Eager = eagerFrom+j < eagerTiles
			if r.Single {
				sw := layout.SingleWidth(t.ar, w)
				if sw > inner {
					sw = inner
				}
				t.Style = template.CSS(fmt.Sprintf("float:none;padding-right:0;margin:0 auto;width:%.3f%%", sw/inner*100))
			} else {
				t.Style = flexCSS(t.ar / r.AR * 100)
			}
			row.Tiles = append(row.Tiles, t)
		}
		if !r.Single && r.AR > r.Sum+1e-4 {
			row.Spacer = flexCSS((r.AR - r.Sum) / r.AR * 100)
		}
		g.Rows = append(g.Rows, row)
	}
	return g
}

func photoTile(kind string, p *store.Photo, href string) Tile {
	t := newTile(kind, p.AR())
	t.ID, t.Href = p.ID, href
	t.Img.Src, t.Img.Alt = "/media/t/"+p.ID+".jpg", p.Title
	return t
}

// ---------------------------------------------------------------- templates

type exifCell struct{ Icon, Label, Value string }

func exifRows(p *store.Photo) [][]exifCell {
	return [][]exifCell{
		{{"aperture", "Aperture", p.Aperture}, {"clock", "Shutter speed", p.Shutter}},
		{{"focal", "Focal length", p.Focal}, {"iso", "ISO", p.ISO}},
		{{"wb", "White balance", p.WhiteBalance}, {"flash", "Flash", p.Flash}},
	}
}

var pageNames = []string{"home", "album", "photo", "search", "license", "error",
	"library", "albums", "album-edit", "upload", "settings", "confirm", "bulk", "login"}

func loadTemplates(assets fs.FS) (map[string]*template.Template, string, error) {
	sprite, err := fs.ReadFile(assets, "web/static/icons/icons.svg")
	if err != nil {
		return nil, "", err
	}
	funcs := template.FuncMap{
		"icon": func(name, cls string) template.HTML {
			return template.HTML(fmt.Sprintf(`<svg class="icon %s" aria-hidden="true"><use xlink:href="#i-%s"></use></svg>`,
				template.HTMLEscapeString(cls), template.HTMLEscapeString(name)))
		},
		"sprite": func() template.HTML { return template.HTML(sprite) },
		"upper":  strings.ToUpper,
		"stars": func(n int) []bool {
			out := make([]bool, 5)
			for i := range out {
				out[i] = i < n
			}
			return out
		},
		"starText": starText,
		"dict": func(kv ...any) map[string]any {
			m := map[string]any{}
			for i := 0; i+1 < len(kv); i += 2 {
				m[fmt.Sprint(kv[i])] = kv[i+1]
			}
			return m
		},
		"join": func(l []string) string { return strings.Join(l, ", ") },
		"fold": strings.EqualFold,
		"dash": func(s string) string {
			if s == "" {
				return "–"
			}
			return s
		},
	}
	root, err := template.New("root").Funcs(funcs).ParseFS(assets, "web/templates/*.html")
	if err != nil {
		return nil, "", err
	}
	pages := map[string]*template.Template{}
	for _, name := range pageNames {
		if root.Lookup(name+".content") == nil {
			return nil, "", fmt.Errorf("template %s.content missing", name)
		}
		t, err := root.Clone()
		if err != nil {
			return nil, "", err
		}
		if _, err := t.New("content").Parse(`{{template "` + name + `.content" .}}`); err != nil {
			return nil, "", err
		}
		pages[name] = t
	}
	// Asset version for cache busting: hash of the CSS and JS.
	h := sha256.New()
	for _, f := range []string{"web/static/css/reirista.css", "web/static/css/dark.css", "web/static/js/reirista.js",
		"web/static/js/raw/canon-data.js", "web/static/js/raw/raw-decode.js", "web/static/js/raw/raw-upload.js", "web/static/js/raw/raw-worker.js"} {
		b, _ := fs.ReadFile(assets, f)
		h.Write(b)
	}
	return pages, hex.EncodeToString(h.Sum(nil))[:10], nil
}

func render(t *template.Template, data any) ([]byte, error) {
	var buf bytes.Buffer
	err := t.ExecuteTemplate(&buf, "base", data)
	return buf.Bytes(), err
}
