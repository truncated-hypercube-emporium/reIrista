// Command reirista serves a self-hosted photo portfolio in the style of Canon's irista.
//
//	reirista                           serve (the default)
//	reirista healthcheck               exit 0 if the local server answers /healthz (for Docker)
//	reirista backup [-keep N] DIR      write DIR/reirista-backup-<time>.tar.gz while running
//	reirista restore [-force] ARCHIVE  unpack a backup into the data directory (server stopped)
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
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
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
		Addr:              fmt.Sprintf(":%d", cfg.Port),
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
		log.Printf("reirista %s listening on :%d (public URL %s, data %s, trusted proxies %s)",
			version, cfg.Port, cfg.BaseURL, cfg.DataDir, proxies)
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
	c := &http.Client{Timeout: 3 * time.Second}
	res, err := c.Get("http://127.0.0.1:" + port + "/healthz")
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
	fs.Usage = func() { fmt.Fprintln(os.Stderr, "usage: reirista backup [-keep N] DIR"); fs.PrintDefaults() }
	fs.Parse(args)
	if fs.NArg() != 1 {
		fs.Usage()
		os.Exit(2)
	}
	name, err := backup.Create(dataDir(), fs.Arg(0), *keep, time.Now())
	if err != nil {
		log.Fatalf("backup failed: %v", err)
	}
	st, _ := os.Stat(name)
	fmt.Printf("backup written: %s (%.1f MB)\n", name, float64(st.Size())/(1<<20))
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
	n, err := backup.Restore(fs.Arg(0), dir, *force)
	if err != nil {
		log.Fatalf("restore failed after %d files: %v", n, err)
	}
	fmt.Printf("restored %d files into %s\n", n, dir)
}
