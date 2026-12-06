// Command learnpath serves the learning path builder on localhost.
package main

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"learnpath"
	"learnpath/internal/adviser"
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
	opts := []web.Option{web.WithLogger(log)}
	// The live adviser exists only with LEARNPATH_LIVE_AI=1 plus a key and a
	// model. Even then it is called only by the explicit page button.
	switch live, err := adviser.ClaudeFromEnv(os.Getenv); {
	case err == nil && !loopbackAddress(addr):
		log.Warn("live adviser requires a loopback listen address; simulated modes only")
	case err == nil:
		name := "Claude API (" + live.Model() + ")"
		opts = append(opts, web.WithLiveAdviser(adviser.Provider{Name: name, Adviser: live}, web.LiveLimits))
		log.Info("live adviser available on explicit request", "model", live.Model())
	case errors.Is(err, adviser.ErrLiveDisabled):
		log.Info("live adviser off; simulated modes only")
	default:
		log.Warn("live adviser not configured; simulated modes only", "reason", err)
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
		WriteTimeout:      15 * time.Second,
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
