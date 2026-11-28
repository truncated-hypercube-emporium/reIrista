// Command reirista serves a self-hosted photo portfolio in the style of Canon's irista.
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
	"reirista/internal/config"
	"reirista/internal/store"
	"reirista/internal/web"
)

var version = "dev"

func main() {
	showVersion := flag.Bool("version", false, "print the version and exit")
	flag.Parse()
	if *showVersion {
		fmt.Println("reirista", version)
		return
	}
	envFile := os.Getenv("REIRISTA_ENV_FILE")
	if envFile == "" {
		envFile = ".env"
	}
	if err := config.LoadEnvFile(envFile); err != nil && !errors.Is(err, os.ErrNotExist) {
		log.Fatalf("reading %s: %v", envFile, err)
	}
	cfg, err := config.Load()
	if err != nil {
		log.Fatalf("config: %v", err)
	}
	if err := os.MkdirAll(cfg.DataDir, 0o755); err != nil {
		log.Fatalf("data dir: %v", err)
	}
	db, err := store.Open(filepath.Join(cfg.DataDir, "reirista.db"))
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
		// No overall read/write timeout: uploads of large RAW batches and album zips can take minutes.
	}
	go func() {
		log.Printf("reirista %s listening on :%d (public URL %s, data %s)", version, cfg.Port, cfg.BaseURL, cfg.DataDir)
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
