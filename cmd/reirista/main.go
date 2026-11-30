// Command reirista serves a self-hosted photo portfolio in the style of Canon's irista.
//
//	reirista                           serve (the default)
//	reirista healthcheck               exit 0 if the local server answers /healthz (for Docker)
//	reirista backup [-keep N] [-every 24h] DIR
//	                                   write DIR/reirista-backup-<time>.tar.gz while running
//	reirista restore [-force] ARCHIVE  unpack a backup into the data directory (server stopped);
//	                                   "-" reads the archive from standard input
//	reirista version
//
// Configuration comes from the environment (see deploy/.env.example). A .env file
// named by REIRISTA_ENV_FILE, or ./.env, is read first if it exists.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"syscall"
	"time"

	"reirista"
	"reirista/internal/backup"
	"reirista/internal/config"
	"reirista/internal/store"
	"reirista/internal/web"
)

var version = "dev"

func main() {
	log.SetFlags(log.LstdFlags)
	envFile := os.Getenv("REIRISTA_ENV_FILE")
	if envFile == "" {
		envFile = ".env"
	}
	if err := config.LoadEnvFile(envFile); err != nil && !errors.Is(err, os.ErrNotExist) {
		log.Fatalf("reading %s: %v", envFile, err)
	}
	cmd, args := "serve", os.Args[1:]
	if len(args) > 0 && args[0] != "" && args[0][0] != '-' {
		cmd, args = args[0], args[1:]
	}
	switch cmd {
	case "serve":
		serve(args)
	case "healthcheck":
		os.Exit(healthcheck())
	case "backup":
		doBackup(args)
	case "restore":
		doRestore(args)
	case "version", "-version", "--version":
		fmt.Println("reirista", version)
	default:
		fmt.Fprintf(os.Stderr, "unknown command %q (serve, healthcheck, backup, restore, version)\n", cmd)
		os.Exit(2)
	}
}

func serve(args []string) {
	fs := flag.NewFlagSet("serve", flag.ExitOnError)
	showVersion := fs.Bool("version", false, "print the version and exit")
	fs.Parse(args)
	if *showVersion {
		fmt.Println("reirista", version)
		return
	}
	cfg, err := config.Load()
	if err != nil {
		log.Fatalf("config: %v", err)
	}
	if err := os.MkdirAll(cfg.DataDir, 0o755); err != nil {
		log.Fatalf("data dir: %v", err)
	}
	db, err := store.Open(filepath.Join(cfg.DataDir, backup.DBName))
	if err != nil {
		log.Fatalf("database: %v", err)
	}
	defer db.Close()

	srv, err := web.New(cfg, db, reirista.Assets)
	if err != nil {
		log.Fatalf("web: %v", err)
	}
	hs := &http.Server{
		Addr:              net.JoinHostPort(cfg.Bind, strconv.Itoa(cfg.Port)),
		Handler:           srv,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
		// No overall read/write timeout: large upload batches and album zips can take minutes.
	}
	go func() {
		proxies := "none"
		if len(cfg.TrustedProxies) > 0 {
			proxies = fmt.Sprint(cfg.TrustedProxies)
		}
		log.Printf("reirista %s listening on %s (public URL %s, data %s, trusted proxies %s)",
			version, hs.Addr, cfg.BaseURL, cfg.DataDir, proxies)
		if err := hs.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatal(err)
		}
	}()
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
	<-stop
	log.Print("shutting down")
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	hs.Shutdown(ctx)
}

// healthcheck needs only the port, so it works without the admin password in its env.
func healthcheck() int {
	port := os.Getenv("REIRISTA_PORT")
	if port == "" {
		port = "8080"
	}
	host := os.Getenv("REIRISTA_BIND")
	if ip := net.ParseIP(host); ip == nil || ip.IsUnspecified() {
		host = "127.0.0.1"
	}
	c := &http.Client{Timeout: 3 * time.Second}
	res, err := c.Get("http://" + net.JoinHostPort(host, port) + "/healthz")
	if err != nil {
		fmt.Fprintln(os.Stderr, "unhealthy:", err)
		return 1
	}
	res.Body.Close()
	if res.StatusCode != http.StatusOK {
		fmt.Fprintln(os.Stderr, "unhealthy: status", res.StatusCode)
		return 1
	}
	return 0
}

func dataDir() string {
	d := os.Getenv("REIRISTA_DATA_DIR")
	if d == "" {
		d = "./data"
	}
	abs, err := filepath.Abs(d)
	if err != nil {
		log.Fatal(err)
	}
	return abs
}

func doBackup(args []string) {
	fs := flag.NewFlagSet("backup", flag.ExitOnError)
	keep := fs.Int("keep", 0, "delete older backups in DIR, keeping this many (0 keeps all)")
	every := fs.Duration("every", 0, "keep running and make a backup this often, e.g. 24h (0 makes one and exits)")
	fs.Usage = func() {
		fmt.Fprintln(os.Stderr, "usage: reirista backup [-keep N] [-every 24h] DIR")
		fs.PrintDefaults()
	}
	fs.Parse(args)
	if fs.NArg() != 1 {
		fs.Usage()
		os.Exit(2)
	}
	if *every == 0 {
		if err := backupOnce(fs.Arg(0), *keep); err != nil {
			log.Fatalf("backup failed: %v", err)
		}
		return
	}
	if *every < time.Minute {
		log.Fatal("-every must be at least 1m")
	}
	// Scheduled mode (Docker). Restarting must not add extra backups, or -keep would
	// soon push out the older days, so the next one is due after the newest on disk.
	for {
		if wait := time.Until(backup.Newest(fs.Arg(0)).Add(*every)); wait > 0 {
			time.Sleep(min(wait, time.Minute)) // short sleeps: correct after suspend
			continue
		}
		if err := backupOnce(fs.Arg(0), *keep); err != nil {
			log.Printf("backup failed, trying again later: %v", err)
			time.Sleep(min(*every, 15*time.Minute))
		}
	}
}

func backupOnce(dir string, keep int) error {
	name, err := backup.Create(dataDir(), dir, keep, time.Now())
	if err != nil {
		return err
	}
	st, err := os.Stat(name)
	if err != nil {
		return err
	}
	fmt.Printf("backup written: %s (%.1f MB)\n", name, float64(st.Size())/(1<<20))
	return nil
}

func doRestore(args []string) {
	fs := flag.NewFlagSet("restore", flag.ExitOnError)
	force := fs.Bool("force", false, "replace an existing database (stop the server first)")
	fs.Usage = func() { fmt.Fprintln(os.Stderr, "usage: reirista restore [-force] ARCHIVE"); fs.PrintDefaults() }
	fs.Parse(args)
	if fs.NArg() != 1 {
		fs.Usage()
		os.Exit(2)
	}
	dir := dataDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		log.Fatal(err)
	}
	archive, cleanup := fs.Arg(0), func() {}
	if archive == "-" {
		var err error
		if archive, cleanup, err = spoolStdin(dir); err != nil {
			log.Fatalf("restore failed: %v", err)
		}
	}
	n, err := backup.Restore(archive, dir, *force)
	cleanup()
	if err != nil {
		log.Fatalf("restore failed after %d files: %v", n, err)
	}
	fmt.Printf("restored %d files into %s\n", n, dir)
}

// spoolStdin saves standard input to a temporary file in dir: the archive is read twice
// (checked, then unpacked). It lets a container restore a file it has no right to open.
func spoolStdin(dir string) (string, func(), error) {
	f, err := os.CreateTemp(dir, ".restore-*.tar.gz")
	if err != nil {
		return "", nil, err
	}
	cleanup := func() { os.Remove(f.Name()) }
	_, err = io.Copy(f, os.Stdin)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		cleanup()
		return "", nil, err
	}
	return f.Name(), cleanup, nil
}
