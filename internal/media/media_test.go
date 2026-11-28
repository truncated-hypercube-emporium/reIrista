package media

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/jpeg"
	"os"
	"testing"
	"time"
)

// exifBlock builds a little-endian TIFF/EXIF segment with the tags the info panel shows.
func exifBlock(orientation uint16) []byte {
	type ent struct {
		tag, typ uint16
		count    uint32
		val      []byte // inline if <= 4 bytes, else stored in the data area
	}
	le := binary.LittleEndian
	u16 := func(v uint16) []byte { b := make([]byte, 2); le.PutUint16(b, v); return append(b, 0, 0) }
	u32 := func(v uint32) []byte { b := make([]byte, 4); le.PutUint32(b, v); return b }
	rat := func(n, d uint32) []byte { return append(u32(n), u32(d)...) }
	asc := func(s string) []byte { return append([]byte(s), 0) }

	ifd := func(base uint32, ents []ent, next uint32) []byte {
		head := 2 + 12*len(ents) + 4
		var dir, data bytes.Buffer
		binary.Write(&dir, le, uint16(len(ents)))
		for _, e := range ents {
			binary.Write(&dir, le, e.tag)
			binary.Write(&dir, le, e.typ)
			binary.Write(&dir, le, e.count)
			if len(e.val) <= 4 {
				v := append([]byte{}, e.val...)
				for len(v) < 4 {
					v = append(v, 0)
				}
				dir.Write(v)
			} else {
				binary.Write(&dir, le, base+uint32(head)+uint32(data.Len()))
				data.Write(e.val)
				if data.Len()%2 == 1 {
					data.WriteByte(0)
				}
			}
		}
		binary.Write(&dir, le, next)
		return append(dir.Bytes(), data.Bytes()...)
	}
	model, mk, lens, dt := asc("Canon EOS 5D Mark III"), asc("Canon"), asc("EF24-70mm f/2.8L II USM"), asc("2015:09:12 14:34:00")
	ifd0Ents := []ent{
		{0x010F, 2, uint32(len(mk)), mk},
		{0x0110, 2, uint32(len(model)), model},
		{0x0112, 3, 1, u16(orientation)},
		{0x8769, 4, 1, nil}, // ExifIFDPointer, patched below
	}
	ifd0Size := len(ifd(8, ifd0Ents, 0))
	exifOff := uint32(8 + ifd0Size)
	ifd0Ents[3].val = u32(exifOff)
	ifd0 := ifd(8, ifd0Ents, 0)
	sub := ifd(exifOff, []ent{
		{0x829A, 5, 1, rat(1, 250)}, // ExposureTime
		{0x829D, 5, 1, rat(28, 10)}, // FNumber
		{0x8827, 3, 1, u16(400)},    // ISO
		{0x9003, 2, uint32(len(dt)), dt},
		{0x9209, 3, 1, u16(0)},     // Flash off
		{0x920A, 5, 1, rat(70, 1)}, // FocalLength
		{0xA403, 3, 1, u16(0)},     // WhiteBalance auto
		{0xA434, 2, uint32(len(lens)), lens},
	}, 0)
	tiffData := append([]byte("II*\x00\x08\x00\x00\x00"), append(ifd0, sub...)...)
	return append([]byte("Exif\x00\x00"), tiffData...)
}

func testJPEG(t *testing.T, w, h int, orientation uint16) []byte {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, color.RGBA{uint8(x), uint8(y), 128, 255})
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 90}); err != nil {
		t.Fatal(err)
	}
	app1 := exifBlock(orientation)
	seg := []byte{0xFF, 0xE1, byte((len(app1) + 2) >> 8), byte(len(app1) + 2)}
	b := buf.Bytes()
	return append(append(append([]byte{}, b[:2]...), append(seg, app1...)...), b[2:]...)
}

func TestIngestReadsExifAndOrients(t *testing.T) {
	lib := Library{Dir: t.TempDir()}
	data := testJPEG(t, 3000, 2000, 6) // landscape pixels, "rotate 90° CW" flag
	p, err := lib.Ingest(data, "C:\\photos\\IMG_0001.JPG", time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	if p.OriginalName != "IMG_0001.JPG" {
		t.Errorf("name %q", p.OriginalName)
	}
	if p.W != 2000 || p.H != 3000 {
		t.Errorf("oriented dims want 2000x3000, got %dx%d", p.W, p.H)
	}
	want := map[string]string{"camera": "Canon EOS 5D Mark III", "lens": "EF24-70mm f/2.8L II USM",
		"aperture": "f/2.8", "shutter": "1/250", "focal": "70 mm", "iso": "400", "wb": "Auto", "flash": "Off"}
	got := map[string]string{"camera": p.Camera, "lens": p.Lens, "aperture": p.Aperture, "shutter": p.Shutter,
		"focal": p.Focal, "iso": p.ISO, "wb": p.WhiteBalance, "flash": p.Flash}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s: want %q got %q", k, v, got[k])
		}
	}
	if p.TakenAt.Format("2006-01-02 15:04") != "2015-09-12 14:34" {
		t.Errorf("taken %v", p.TakenAt)
	}
	for size, wantW, wantH := "l", 1067, 1600; ; {
		f, err := os.Open(lib.DerivedPath(size, p.ID))
		if err != nil {
			t.Fatal(err)
		}
		cfg, err := jpeg.DecodeConfig(f)
		f.Close()
		if err != nil {
			t.Fatal(err)
		}
		if cfg.Width != wantW || cfg.Height != wantH {
			t.Errorf("%s: want %dx%d got %dx%d", size, wantW, wantH, cfg.Width, cfg.Height)
		}
		if size == "t" {
			break
		}
		size, wantW, wantH = "t", 267, 400
	}
	orig, _ := os.ReadFile(lib.OriginalPath(p.ID))
	if !bytes.Equal(orig, data) {
		t.Error("original must be stored byte-for-byte")
	}
	lib.Remove(p.ID)
	if _, err := os.Stat(lib.OriginalPath(p.ID)); !os.IsNotExist(err) {
		t.Error("Remove left the original behind")
	}
}

func TestIngestRejectsNonJPEG(t *testing.T) {
	lib := Library{Dir: t.TempDir()}
	if _, err := lib.Ingest([]byte("\x89PNG\r\n\x1a\nxxxx"), "a.png", time.Now()); err != ErrUnsupported {
		t.Fatalf("want ErrUnsupported, got %v", err)
	}
	if _, err := lib.Ingest([]byte{0xFF, 0xD8, 0xFF, 0xE0, 1, 2}, "broken.jpg", time.Now()); err == nil {
		t.Fatal("truncated JPEG should fail")
	}
}
