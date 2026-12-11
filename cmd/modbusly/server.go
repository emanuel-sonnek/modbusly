package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"sync"
	"time"

	"github.com/emanuel-sonnek/modbusly/internal/access"
	"github.com/emanuel-sonnek/modbusly/internal/device"
	"github.com/emanuel-sonnek/modbusly/internal/httpapi"
	"github.com/emanuel-sonnek/modbusly/internal/session"
)

// HTTP server limits (docs/security.md, "Resource limits"). WriteTimeout
// bounds whole responses, including the Modbus transaction an API request
// waits for, so it is longer than the longest response timeout a
// connection may have (60 s). A streaming endpoint, such as an event
// stream, must lift it per request with http.ResponseController.
const (
	readHeaderTimeout = 5 * time.Second
	readTimeout       = 30 * time.Second
	writeTimeout      = 90 * time.Second
	idleTimeout       = 2 * time.Minute
	maxHeaderBytes    = 64 << 10
	shutdownTimeout   = 5 * time.Second
)

// sweepInterval is how often expired sessions are ended, which closes
// their connections.
const sweepInterval = time.Minute

// siteConfig describes the site to serve.
type siteConfig struct {
	// port is the bound port; hosts are the Host names accepted besides
	// the loopback names (access.NewPolicy).
	port    uint16
	hosts   []string
	token   string
	exposed bool
	logger  *slog.Logger
	ui      http.Handler
	// devices stores the saved devices; nil if they are unavailable.
	devices *device.Store
}

// site is the assembled application: access controls, sessions, the
// connection manager and the HTTP handler.
type site struct {
	handler  http.Handler
	sessions *access.Sessions
	manager  *session.Manager
	logger   *slog.Logger
}

// newSite wires the packages together. Ending a session closes its
// connections.
func newSite(cfg siteConfig) (*site, error) {
	policy, err := access.NewPolicy(cfg.port, cfg.hosts, cfg.logger)
	if err != nil {
		return nil, err
	}
	manager := session.NewManager(session.Limits{}, cfg.logger)
	sessions, err := access.NewSessions(access.SessionsConfig{
		Token:   cfg.token,
		OnStart: manager.StartSession,
		OnEnd:   manager.EndSession,
		Logger:  cfg.logger,
	})
	if err != nil {
		return nil, err
	}
	h := httpapi.NewHandler(httpapi.Config{
		Policy:   policy,
		Sessions: sessions,
		Manager:  manager,
		Devices:  cfg.devices,
		UI:       cfg.ui,
		Version:  version,
		Exposed:  cfg.exposed,
		Logger:   cfg.logger,
	})
	return &site{handler: h, sessions: sessions, manager: manager, logger: cfg.logger}, nil
}

// run serves the site on ln until ctx is cancelled. Expired sessions are
// swept meanwhile. At the end every Modbus connection is closed, before
// the HTTP server waits for open requests, so that requests waiting for a
// device return at once.
func (s *site) run(ctx context.Context, ln net.Listener) error {
	sweepCtx, stopSweep := context.WithCancel(ctx)
	var wg sync.WaitGroup
	wg.Go(func() {
		t := time.NewTicker(sweepInterval)
		defer t.Stop()
		for {
			select {
			case <-sweepCtx.Done():
				return
			case <-t.C:
				s.sessions.Sweep()
			}
		}
	})
	err := serve(ctx, ln, s.handler, s.logger, s.manager.Shutdown)
	stopSweep()
	wg.Wait()
	s.sessions.EndAll()
	s.manager.Shutdown()
	return err
}

// serve serves h on ln until ctx is cancelled, then calls beforeShutdown
// and shuts down gracefully, giving open requests up to shutdownTimeout to
// finish.
func serve(ctx context.Context, ln net.Listener, h http.Handler, logger *slog.Logger, beforeShutdown func()) error {
	srv := &http.Server{
		Handler:           h,
		ReadHeaderTimeout: readHeaderTimeout,
		ReadTimeout:       readTimeout,
		WriteTimeout:      writeTimeout,
		IdleTimeout:       idleTimeout,
		MaxHeaderBytes:    maxHeaderBytes,
		ErrorLog:          slog.NewLogLogger(logger.Handler(), slog.LevelWarn),
	}

	serveErr := make(chan error, 1)
	go func() { serveErr <- srv.Serve(ln) }()

	select {
	case err := <-serveErr:
		return fmt.Errorf("serve: %w", err)
	case <-ctx.Done():
	}

	if beforeShutdown != nil {
		beforeShutdown()
	}
	shutdownCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), shutdownTimeout)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		return fmt.Errorf("shut down: %w", err)
	}
	if err := <-serveErr; !errors.Is(err, http.ErrServerClosed) {
		return fmt.Errorf("serve: %w", err)
	}
	return nil
}
