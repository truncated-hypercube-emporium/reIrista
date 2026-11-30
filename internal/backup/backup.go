// Package backup writes and restores a Reirista data directory as one .tar.gz.
//
// The database is copied with SQLite's VACUUM INTO, which gives a consistent snapshot
// while the server keeps running. Photos are plain files that are only ever written
// once (atomically, by rename), so copying them live is safe.
package backup

import (
	"archive/tar"
	"compress/gzip"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

const (
	DBName = "reirista.db"
	prefix = "reirista-backup-"
)

// Create writes <dir>/reirista-backup-<timestamp>.tar.gz and returns its path.
// With keep > 0, older backups in dir beyond the newest keep are deleted.
func Create(dataDir, dir string, keep int, now time.Time) (string, error) {
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return "", err
	}
	snap, err := os.CreateTemp(dir, ".snapshot-*.db")
	if err != nil {
		return "", err
	}
	snapPath := snap.Name()
	snap.Close()
	os.Remove(snapPath) // VACUUM INTO needs the target not to exist
	defer os.Remove(snapPath)
	if err := snapshot(filepath.Join(dataDir, DBName), snapPath); err != nil {
		return "", fmt.Errorf("database snapshot: %w", err)
	}

	name := filepath.Join(dir, prefix+now.UTC().Format("20060102-150405")+".tar.gz")
	tmp := name + ".partial"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o640)
	if err != nil {
		return "", err
	}
	ok := false
	defer func() {
		if !ok {
			f.Close()
			os.Remove(tmp)
		}
	}()
	gz := gzip.NewWriter(f)
	tw := tar.NewWriter(gz)
	if err := addFile(tw, snapPath, DBName); err != nil {
		return "", err
	}
	for _, sub := range []string{"originals", "derived"} {
		root := filepath.Join(dataDir, sub)
		err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				if errors.Is(err, fs.ErrNotExist) {
					return nil
				}
				return err
			}
			if d.IsDir() || strings.HasSuffix(p, ".tmp") {
				return nil
			}
			rel, _ := filepath.Rel(dataDir, p)
			return addFile(tw, p, filepath.ToSlash(rel))
		})
		if err != nil {
			return "", err
		}
	}
	if err := tw.Close(); err != nil {
		return "", err
	}
	if err := gz.Close(); err != nil {
		return "", err
	}
	if err := f.Sync(); err != nil {
		return "", err
	}
	if err := f.Close(); err != nil {
		return "", err
	}
	if err := os.Rename(tmp, name); err != nil {
		return "", err
	}
	ok = true
	if keep > 0 {
		prune(dir, keep)
	}
	return name, nil
}

func snapshot(db, dst string) error {
	if _, err := os.Stat(db); err != nil {
		return err
	}
	conn, err := sql.Open("sqlite", "file:"+db+"?mode=ro&_pragma=busy_timeout(10000)")
	if err != nil {
		return err
	}
	defer conn.Close()
	_, err = conn.Exec(`VACUUM INTO ?`, dst)
	return err
}

func addFile(tw *tar.Writer, path, name string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return err
	}
	if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: st.Size(), ModTime: st.ModTime(),
		Typeflag: tar.TypeReg}); err != nil {
		return err
	}
	_, err = io.Copy(tw, f)
	return err
}

func prune(dir string, keep int) {
	matches, _ := filepath.Glob(filepath.Join(dir, prefix+"*.tar.gz"))
	sort.Strings(matches) // timestamps sort lexically
	for len(matches) > keep {
		os.Remove(matches[0])
		matches = matches[1:]
	}
}

// Restore unpacks an archive into dataDir. It refuses to overwrite an existing
// database unless force is set. Only regular files under reirista.db, originals/ and
// derived/ are accepted; anything else in the archive is an error.
func Restore(archive, dataDir string, force bool) (int, error) {
	if _, err := os.Stat(filepath.Join(dataDir, DBName)); err == nil && !force {
		return 0, fmt.Errorf("%s already has a database; stop the server and pass -force to replace it", dataDir)
	}
	f, err := os.Open(archive)
	if err != nil {
		return 0, err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return 0, fmt.Errorf("not a Reirista backup: %w", err)
	}
	tr := tar.NewReader(gz)
	n := 0
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return n, err
		}
		if h.Typeflag != tar.TypeReg {
			return n, fmt.Errorf("unexpected entry %q in backup", h.Name)
		}
		name := filepath.FromSlash(h.Name)
		clean := filepath.Clean(name)
		if filepath.IsAbs(clean) || strings.HasPrefix(clean, "..") ||
			!(clean == DBName || strings.HasPrefix(clean, "originals"+string(filepath.Separator)) ||
				strings.HasPrefix(clean, "derived"+string(filepath.Separator))) {
			return n, fmt.Errorf("refusing unsafe path %q in backup", h.Name)
		}
		dst := filepath.Join(dataDir, clean)
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return n, err
		}
		tmp := dst + ".restore"
		out, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o644)
		if err != nil {
			return n, err
		}
		if _, err := io.Copy(out, tr); err != nil {
			out.Close()
			return n, err
		}
		if err := out.Close(); err != nil {
			return n, err
		}
		if clean == DBName { // drop any stale WAL from the database being replaced
			os.Remove(dst + "-wal")
			os.Remove(dst + "-shm")
		}
		if err := os.Rename(tmp, dst); err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}
