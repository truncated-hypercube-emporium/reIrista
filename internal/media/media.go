// Package media ingests uploaded photos: it checks the file, reads EXIF, applies
// the EXIF orientation and writes irista's two derived sizes (pure Go, no libvips):
//
//	t: grid tile, 400px tall (irista's url_detail size)
//	l: viewer and slideshow, 1600px on the long edge
//
// Originals are kept byte-for-byte. Files live under the data directory:
//
//	originals/<ab>/<id>.jpg   derived/t/<ab>/<id>.jpg   derived/l/<ab>/<id>.jpg
package media

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/rwcarlsen/goexif/exif"
	"github.com/rwcarlsen/goexif/mknote"
	"github.com/rwcarlsen/goexif/tiff"
	"golang.org/x/image/draw"

	"reirista/internal/store"
)

var ErrUnsupported = errors.New("unsupported file: only JPEG photos can be uploaded; Canon RAW files (CR2, CRW, CR3) are developed in your browser first, which needs JavaScript")

const (
	TileHeight = 400
	LargeEdge  = 1600
	MaxPixels  = 100_000_000 // refuse decompression bombs (100 MP)
)

// lensModel is EXIF 0xA434. goexif has no name for it and drops unknown tags,
// so lensParser loads it from the EXIF sub-IFD itself.
const lensModel exif.FieldName = "LensModel"

type lensParser struct{}

func (lensParser) Parse(x *exif.Exif) error {
	tag, err := x.Get(exif.ExifIFDPointer)
	if err != nil {
		return nil
	}
	off, err := tag.Int64(0)
	if err != nil {
		return nil
	}
	r := bytes.NewReader(x.Raw)
	if _, err := r.Seek(off, 0); err != nil {
		return nil
	}
	d, _, err := tiff.DecodeDir(r, x.Tiff.Order)
	if err != nil {
		return nil
	}
	x.LoadTags(d, map[uint16]exif.FieldName{0xA434: lensModel}, false)
	return nil
}

func init() { exif.RegisterParsers(lensParser{}, mknote.Canon) }

type Library struct{ Dir string }

func shard(id string) string { return id[:2] }

func (l Library) OriginalPath(id string) string {
	return filepath.Join(l.Dir, "originals", shard(id), id+".jpg")
}

func (l Library) DerivedPath(size, id string) string {
	return filepath.Join(l.Dir, "derived", size, shard(id), id+".jpg")
}

// Ingest stores one uploaded file and returns its metadata. It does not touch the
// database; the caller inserts the Photo.
func (l Library) Ingest(data []byte, name string, now time.Time) (*store.Photo, error) {
	if len(data) < 4 || data[0] != 0xFF || data[1] != 0xD8 || data[2] != 0xFF {
		return nil, ErrUnsupported
	}
	cfg, err := jpeg.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("not a readable JPEG: %w", err)
	}
	if cfg.Width*cfg.Height > MaxPixels {
		return nil, fmt.Errorf("image too large: %dx%d", cfg.Width, cfg.Height)
	}
	sum := sha256.Sum256(data)
	p := &store.Photo{
		ID: store.NewID(), OriginalName: cleanName(name), Ext: "jpg",
		Bytes: int64(len(data)), SHA256: hex.EncodeToString(sum[:]),
		TakenAt: now.UTC(), UploadedAt: now.UTC(),
	}
	orientation := 1
	if x, err := exif.Decode(bytes.NewReader(data)); err == nil {
		orientation = readExif(x, p)
	}

	img, err := jpeg.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("decode: %w", err)
	}
	large := resizeLongEdge(img, LargeEdge)
	large = orient(large, orientation)
	// Dimensions shown to viewers are the oriented original's.
	p.W, p.H = cfg.Width, cfg.Height
	if orientation >= 5 {
		p.W, p.H = cfg.Height, cfg.Width
	}
	tile := resizeHeight(large, TileHeight)

	if err := writeFile(l.OriginalPath(p.ID), data); err != nil {
		return nil, err
	}
	if err := writeJPEG(l.DerivedPath("l", p.ID), large, 85); err != nil {
		return nil, err
	}
	if err := writeJPEG(l.DerivedPath("t", p.ID), tile, 80); err != nil {
		return nil, err
	}
	return p, nil
}

// Remove deletes a photo's files.
func (l Library) Remove(id string) {
	os.Remove(l.OriginalPath(id))
	os.Remove(l.DerivedPath("l", id))
	os.Remove(l.DerivedPath("t", id))
}

func cleanName(n string) string {
	n = filepath.Base(strings.ReplaceAll(n, "\\", "/"))
	if len(n) > 200 {
		n = n[:200]
	}
	if n == "." || n == "/" || n == "" {
		return "photo.jpg"
	}
	return n
}

// ---------------------------------------------------------------- EXIF

func readExif(x *exif.Exif, p *store.Photo) int {
	str := func(f exif.FieldName) string {
		t, err := x.Get(f)
		if err != nil {
			return ""
		}
		s, err := t.StringVal()
		if err != nil {
			return ""
		}
		return strings.TrimSpace(strings.Trim(s, "\x00"))
	}
	rat := func(f exif.FieldName) (float64, bool) {
		t, err := x.Get(f)
		if err != nil {
			return 0, false
		}
		n, d, err := t.Rat2(0)
		if err != nil || d == 0 {
			return 0, false
		}
		return float64(n) / float64(d), true
	}
	integer := func(f exif.FieldName) (int, bool) {
		t, err := x.Get(f)
		if err != nil {
			return 0, false
		}
		v, err := t.Int(0)
		return v, err == nil
	}

	if t, err := x.DateTime(); err == nil && t.Year() > 1970 {
		// EXIF times carry no zone; keep the wall-clock time as shot.
		p.TakenAt = time.Date(t.Year(), t.Month(), t.Day(), t.Hour(), t.Minute(), t.Second(), 0, time.UTC)
	}
	model, make_ := str(exif.Model), str(exif.Make)
	p.Camera = model
	if make_ != "" && model != "" && !strings.HasPrefix(strings.ToLower(model), strings.ToLower(strings.Fields(make_)[0])) {
		p.Camera = make_ + " " + model
	}
	p.Lens = str(lensModel)
	if p.Lens == "" {
		p.Lens = str(mknote.LensModel) // Canon makernote
	}
	if v, ok := rat(exif.FNumber); ok {
		p.Aperture = "f/" + trimFloat(v)
	}
	if v, ok := rat(exif.ExposureTime); ok && v > 0 {
		if v < 1 {
			p.Shutter = "1/" + strconv.Itoa(int(math.Round(1/v)))
		} else {
			p.Shutter = trimFloat(v) + "\""
		}
	}
	if v, ok := rat(exif.FocalLength); ok {
		p.Focal = trimFloat(v) + " mm"
	}
	if v, ok := integer(exif.ISOSpeedRatings); ok {
		p.ISO = strconv.Itoa(v)
	}
	if v, ok := integer(exif.WhiteBalance); ok {
		p.WhiteBalance = map[int]string{0: "Auto", 1: "Manual"}[v]
	}
	if v, ok := integer(exif.Flash); ok {
		if v&1 == 1 {
			p.Flash = "On"
		} else {
			p.Flash = "Off"
		}
	}
	p.Author = str(exif.Artist)
	p.Copyright = str(exif.Copyright)
	if v, ok := integer(exif.Orientation); ok && v >= 1 && v <= 8 {
		return v
	}
	return 1
}

func trimFloat(v float64) string {
	s := strconv.FormatFloat(math.Round(v*10)/10, 'f', 1, 64)
	return strings.TrimSuffix(s, ".0")
}

// ---------------------------------------------------------------- pixels

func resizeLongEdge(src image.Image, edge int) image.Image {
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= edge && h <= edge {
		return toRGBA(src)
	}
	if w >= h {
		return scale(src, edge, int(math.Round(float64(h)*float64(edge)/float64(w))))
	}
	return scale(src, int(math.Round(float64(w)*float64(edge)/float64(h))), edge)
}

func resizeHeight(src image.Image, height int) image.Image {
	b := src.Bounds()
	if b.Dy() <= height {
		return src
	}
	return scale(src, int(math.Round(float64(b.Dx())*float64(height)/float64(b.Dy()))), height)
}

// scale halves with a cheap filter while the source is much larger, then finishes
// with Catmull-Rom: close to libvips quality at a fraction of the cost.
func scale(src image.Image, w, h int) image.Image {
	if w < 1 {
		w = 1
	}
	if h < 1 {
		h = 1
	}
	cur := src
	for cur.Bounds().Dx() > 3*w && cur.Bounds().Dy() > 3*h {
		b := cur.Bounds()
		half := image.NewRGBA(image.Rect(0, 0, (b.Dx()+1)/2, (b.Dy()+1)/2))
		draw.ApproxBiLinear.Scale(half, half.Bounds(), cur, b, draw.Src, nil)
		cur = half
	}
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.CatmullRom.Scale(dst, dst.Bounds(), cur, cur.Bounds(), draw.Src, nil)
	return dst
}

func toRGBA(src image.Image) *image.RGBA {
	if r, ok := src.(*image.RGBA); ok {
		return r
	}
	b := src.Bounds()
	dst := image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	draw.Draw(dst, dst.Bounds(), src, b.Min, draw.Src)
	return dst
}

// orient applies EXIF orientation 1–8.
func orient(src image.Image, o int) image.Image {
	if o <= 1 || o > 8 {
		return src
	}
	s := toRGBA(src)
	w, h := s.Bounds().Dx(), s.Bounds().Dy()
	dw, dh := w, h
	if o >= 5 {
		dw, dh = h, w
	}
	dst := image.NewRGBA(image.Rect(0, 0, dw, dh))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			var dx, dy int
			switch o {
			case 2:
				dx, dy = w-1-x, y
			case 3:
				dx, dy = w-1-x, h-1-y
			case 4:
				dx, dy = x, h-1-y
			case 5:
				dx, dy = y, x
			case 6:
				dx, dy = h-1-y, x
			case 7:
				dx, dy = h-1-y, w-1-x
			case 8:
				dx, dy = y, w-1-x
			}
			i, j := s.PixOffset(x, y), dst.PixOffset(dx, dy)
			copy(dst.Pix[j:j+4], s.Pix[i:i+4])
		}
	}
	return dst
}

func writeJPEG(path string, img image.Image, q int) error {
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: q}); err != nil {
		return err
	}
	return writeFile(path, buf.Bytes())
}

func writeFile(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
