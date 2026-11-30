package backup

import (
	"archive/tar"
	"compress/gzip"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"reirista/internal/store"
)

func TestBackupRestoreWhileOpen(t *testing.T) {
	data := t.TempDir()
	db, err := store.Open(filepath.Join(data, DBName))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close() // the server keeps the database open during a backup
	if _, err := db.CreateAlbum("Ring Road"); err != nil {
		t.Fatal(err)
	}
	db.SetSetting("owner", "Alex Sample")
	for _, p := range []string{"originals/ab/abcdefabcdef.jpg", "derived/t/ab/abcdefabcdef.jpg", "derived/l/ab/abcdefabcdef.jpg"} {
		os.MkdirAll(filepath.Join(data, filepath.Dir(p)), 0o755)
		os.WriteFile(filepath.Join(data, p), []byte("jpeg:"+p), 0o644)
	}
	os.WriteFile(filepath.Join(data, "originals/ab/half-written.jpg.tmp"), []byte("x"), 0o644)

	out := t.TempDir()
	var names []string
	for i := 0; i < 4; i++ {
		name, err := Create(data, out, 3, time.Date(2026, 11, 28, 12, 0, i, 0, time.UTC))
		if err != nil {
			t.Fatal(err)
		}
		names = append(names, name)
	}
	left, _ := filepath.Glob(filepath.Join(out, "reirista-backup-*.tar.gz"))
	if len(left) != 3 || left[0] != names[1] {
		t.Fatalf("keep=3 should leave the 3 newest, got %v", left)
	}
	if partial, _ := filepath.Glob(filepath.Join(out, "*.partial")); len(partial) != 0 {
		t.Fatal("partial archive left behind")
	}

	// Restore into an empty directory and check the database and photos are intact.
	dst := t.TempDir()
	n, err := Restore(names[3], dst, false)
	if err != nil {
		t.Fatal(err)
	}
	if n != 4 {
		t.Fatalf("want 4 files restored (db + 3 photos, no .tmp), got %d", n)
	}
	rdb, err := store.Open(filepath.Join(dst, DBName))
	if err != nil {
		t.Fatal(err)
	}
	defer rdb.Close()
	if a, err := rdb.AlbumBySlug("ring-road"); err != nil || a.Title != "Ring Road" {
		t.Fatalf("album not restored: %v", err)
	}
	if rdb.Setting("owner", "") != "Alex Sample" {
		t.Fatal("settings not restored")
	}
	if b, _ := os.ReadFile(filepath.Join(dst, "originals/ab/abcdefabcdef.jpg")); string(b) != "jpeg:originals/ab/abcdefabcdef.jpg" {
		t.Fatal("photo not restored")
	}
	// Refuses to overwrite a live database without -force.
	if _, err := Restore(names[3], dst, false); err == nil || !strings.Contains(err.Error(), "-force") {
		t.Fatalf("should refuse to overwrite, got %v", err)
	}
}

func TestRestoreRejectsUnsafePaths(t *testing.T) {
	for _, bad := range []string{"../evil", "/etc/passwd", "originals/../../evil", "notes.txt"} {
		dir := t.TempDir()
		arch := filepath.Join(dir, "b.tar.gz")
		f, _ := os.Create(arch)
		gz := gzip.NewWriter(f)
		tw := tar.NewWriter(gz)
		tw.WriteHeader(&tar.Header{Name: bad, Mode: 0o644, Size: 1, Typeflag: tar.TypeReg})
		tw.Write([]byte("x"))
		tw.Close()
		gz.Close()
		f.Close()
		if _, err := Restore(arch, filepath.Join(dir, "data"), false); err == nil {
			t.Errorf("%q: restore should refuse", bad)
		}
	}
}

// A damaged archive must be noticed before anything is replaced.
func TestRestoreDamagedChangesNothing(t *testing.T) {
	data, out := t.TempDir(), t.TempDir()
	db, err := store.Open(filepath.Join(data, DBName))
	if err != nil {
		t.Fatal(err)
	}
	db.CreateAlbum("Kept")
	db.Close()
	os.MkdirAll(filepath.Join(data, "originals"), 0o755)
	noise := make([]byte, 64<<10)
	for i := range noise {
		noise[i] = byte(i*i>>3 ^ i*7)
	}
	os.WriteFile(filepath.Join(data, "originals", "a.jpg"), noise, 0o644)
	name, err := Create(data, out, 0, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	good, _ := os.ReadFile(name)
	flipped := append([]byte(nil), good...)
	flipped[len(flipped)-6] ^= 0xFF // inside the gzip checksum
	dbBefore, _ := os.ReadFile(filepath.Join(data, DBName))
	for what, b := range map[string][]byte{"truncated": good[:len(good)/2], "bad checksum": flipped, "cut at end": good[:len(good)-4]} {
		bad := filepath.Join(out, "bad.tar.gz")
		os.WriteFile(bad, b, 0o644)
		n, err := Restore(bad, data, true)
		if err == nil || n != 0 {
			t.Errorf("%s: want an error and 0 files, got %d, %v", what, n, err)
		}
		if now, _ := os.ReadFile(filepath.Join(data, DBName)); string(now) != string(dbBefore) {
			t.Errorf("%s: the database was touched", what)
		}
	}
	if n, err := Restore(name, data, true); err != nil || n != 2 {
		t.Fatalf("good backup: %d, %v", n, err)
	}
}

func TestNewestAndStaleLeftovers(t *testing.T) {
	dir := t.TempDir()
	if !Newest(dir).IsZero() {
		t.Fatal("empty folder should have no newest backup")
	}
	for _, s := range []string{"20261128-120000", "20261130-081500", "20261129-235959"} {
		os.WriteFile(filepath.Join(dir, prefix+s+".tar.gz"), nil, 0o644)
	}
	if got := Newest(dir); !got.Equal(time.Date(2026, 11, 30, 8, 15, 0, 0, time.UTC)) {
		t.Fatalf("newest = %v", got)
	}
	now := time.Now()
	old, fresh := filepath.Join(dir, prefix+"1.tar.gz.partial"), filepath.Join(dir, prefix+"2.tar.gz.partial")
	os.WriteFile(old, nil, 0o644)
	os.WriteFile(fresh, nil, 0o644)
	os.Chtimes(old, now.Add(-25*time.Hour), now.Add(-25*time.Hour))
	removeStale(dir, now)
	if _, err := os.Stat(old); err == nil {
		t.Error("old leftover kept")
	}
	if _, err := os.Stat(fresh); err != nil {
		t.Error("a backup in progress was deleted")
	}
}
