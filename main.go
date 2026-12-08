// Command skillpath serves a web app that builds learning paths from a skill
// profile and a goal.
package main

import (
	"bytes"
	"context"
	_ "embed"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/donbytyqi/skillpath/internal/advisor"
	"github.com/donbytyqi/skillpath/internal/learning"
	"github.com/donbytyqi/skillpath/internal/sqlite"
	"github.com/donbytyqi/skillpath/internal/web"
)

//go:embed skills.json
var taxonomyJSON []byte

func main() {
	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	if err := run(log); err != nil {
		log.Error("skillpath stopped", "err", err)
		os.Exit(1)
	}
}

func run(log *slog.Logger) error {
	addr := flag.String("addr", "localhost:8080", "address to listen on")
	dbPath := flag.String("db", "skillpath.db", "path to the SQLite database file")
	flag.Parse()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	taxonomy, err := learning.ParseTaxonomy(bytes.NewReader(taxonomyJSON))
	if err != nil {
		return err
	}
	if _, err := learning.NewCatalog(taxonomy); err != nil {
		return fmt.Errorf("checking taxonomy: %w", err)
	}

	store, err := sqlite.Open(ctx, *dbPath)
	if err != nil {
		return err
	}
	defer store.Close()
	if err := store.SeedTaxonomy(ctx, taxonomy); err != nil {
		return err
	}

	server, err := web.NewServer(store, advisor.New(os.Getenv("SKILLPATH_MODEL")), log)
	if err != nil {
		return err
	}
	handler := server.Routes()
	if web.LoopbackHost(*addr) {
		handler = web.LocalOnly(handler)
	} else {
		log.Warn("listening beyond this machine: there is no login, so anyone who can reach it can use it", "addr", *addr)
	}
	httpServer := &http.Server{
		Addr:              *addr,
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
		// Requests end with the process, so an AI call in flight does not
		// hold up shutdown.
		BaseContext: func(net.Listener) context.Context { return ctx },
	}

	serveErr := make(chan error, 1)
	go func() { serveErr <- httpServer.ListenAndServe() }()
	log.Info("listening", "url", "http://"+*addr)

	select {
	case err := <-serveErr:
		return err
	case <-ctx.Done():
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := httpServer.Shutdown(shutdownCtx); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return fmt.Errorf("shutting down: %w", err)
	}
	return nil
}
