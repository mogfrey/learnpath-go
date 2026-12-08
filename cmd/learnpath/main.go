// Command learnpath serves the learning path builder on localhost.
package main

import (
	"bytes"
	"context"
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

	"learnpath"
	"learnpath/internal/adviser"
	"learnpath/internal/learning"
	"learnpath/internal/skills"
	"learnpath/internal/store"
	"learnpath/internal/web"
)

func main() {
	addr := flag.String("addr", "127.0.0.1:8080", "listen address")
	data := flag.String("data", "data/state.json", "path of the JSON state file")
	flag.Parse()

	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	if err := run(*addr, *data, log); err != nil {
		log.Error("exit", "err", err)
		os.Exit(1)
	}
}

func run(addr, dataPath string, log *slog.Logger) error {
	g, err := skills.Parse(bytes.NewReader(learnpath.SkillsJSON))
	if err != nil {
		return err
	}
	cat, err := loadCatalog(log)
	if err != nil {
		return err
	}
	opts := []web.Option{web.WithLogger(log), web.WithCatalog(cat)}
	// Live tips are local, explicitly enabled, and only requested by the user.
	switch live, err := adviser.OllamaFromEnv(os.Getenv); {
	case err == nil && !loopbackAddress(addr):
		log.Warn("live adviser requires a loopback listen address; simulated modes only")
	case err == nil:
		limits := web.LiveLimits
		limits.Timeout = adviser.OllamaTimeout
		name := "local Ollama (" + live.Model() + ")"
		opts = append(opts,
			web.WithLiveAdviser(adviser.Provider{Name: name, Label: "local Ollama", Adviser: live}, limits),
			web.WithExerciseWriter(name, live))
		log.Info("local Ollama tips and exercise generation available on explicit request", "model", live.Model())
	case errors.Is(err, adviser.ErrLiveDisabled):
		log.Info("live adviser off; simulated modes only")
	default:
		log.Warn("local Ollama adviser not configured; simulated modes only", "reason", err)
	}
	h, err := web.New(g, store.New(dataPath), opts...)
	if err != nil {
		return err
	}
	srv := &http.Server{
		Addr:              addr,
		Handler:           h,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      adviser.OllamaTimeout + 15*time.Second,
		IdleTimeout:       60 * time.Second,
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	errc := make(chan error, 1)
	go func() {
		log.Info("listening", "url", "http://"+addr, "skills", g.Len(), "data", dataPath)
		errc <- srv.ListenAndServe()
	}()

	select {
	case err := <-errc:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	case <-ctx.Done():
		log.Info("shutting down")
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		return srv.Shutdown(shutdownCtx)
	}
}

// loadCatalog picks the built-in exercises: the embedded offline catalog
// (skills.enriched.json) when it was present at build time, else the
// hand-written starter set with a loud warning. The checklist artifact
// (skills.checklists.json), when present, adds mini-tasks to that catalog.
// A present but invalid artifact stops the server instead of silently
// falling back.
func loadCatalog(log *slog.Logger) (*learning.Catalog, error) {
	data, ok := learnpath.EnrichedJSON()
	checks, checksOK := learnpath.ChecklistsJSON()
	cat, err := learning.LoadCatalogs(learnpath.SkillsJSON, data, ok, checks, checksOK)
	switch {
	case err != nil && checksOK:
		return nil, fmt.Errorf("embedded %s or %s rejected; fix or remove it and rebuild: %w", learning.EnrichedFile, learning.ChecklistFile, err)
	case err != nil:
		return nil, fmt.Errorf("embedded %s rejected; fix or remove it and rebuild: %w", learning.EnrichedFile, err)
	case !ok:
		log.Warn("OFFLINE EXERCISE CATALOG MISSING: "+learning.EnrichedFile+" was not embedded at build time; "+
			"using the hand-written starter set and a generic exercise for other skills. Add the file and rebuild.",
			"starter_exercises", cat.Len())
	default:
		log.Info("offline exercise catalog loaded", "file", learning.EnrichedFile, "exercises", cat.Len())
	}
	switch {
	case checksOK:
		log.Info("mini-task checklists loaded", "file", learning.ChecklistFile, "checklists", cat.Checklists())
	case ok:
		log.Info("mini-task checklists not present; milestones show no checklist", "file", learning.ChecklistFile)
	}
	return cat, nil
}

// loopbackAddress prevents the unauthenticated live endpoint being exposed
// on a network interface even when its credentials are configured.
func loopbackAddress(addr string) bool {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return false
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}
