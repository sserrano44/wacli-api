package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/steipete/wacli/internal/api"
	appPkg "github.com/steipete/wacli/internal/app"
)

func newServeCmd(flags *rootFlags) *cobra.Command {
	var host string
	var port int
	var tlsCert string
	var tlsKey string
	var runSync bool
	var downloadMedia bool

	cmd := &cobra.Command{
		Use:   "serve",
		Short: "Start the HTTP API server",
		Long: `Start the HTTP API server on the configured host/port.

The server binds to 127.0.0.1 by default. Exposing it to the network
requires --host 0.0.0.0 (with a clear warning at startup) — anyone who
can reach the port and possesses a valid API key can read/send as you.

The server acquires the same flock the CLI uses, so it cannot run
concurrently with ` + "`wacli sync --follow`" + ` or most other commands. The
server itself runs the sync loop in the background (see --sync).`,
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx, stop := signalContext()
			defer stop()

			a, lk, err := newApp(ctx, flags, true, false)
			if err != nil {
				return err
			}
			defer closeApp(a, lk)

			if err := a.EnsureAuthed(); err != nil {
				return err
			}

			if strings.TrimSpace(host) == "" {
				host = "127.0.0.1"
			}
			if host == "0.0.0.0" || host == "::" {
				fmt.Fprintf(os.Stderr,
					"WARNING: binding to %s exposes WhatsApp access to every host that can reach port %d.\n"+
						"         Only do this on a trusted network and ensure your API keys are tightly scoped.\n\n",
					host, port,
				)
			}
			addr := net.JoinHostPort(host, fmt.Sprintf("%d", port))

			logger := slog.New(slog.NewJSONHandler(os.Stderr, nil))

			srv, err := api.New(api.Deps{
				App:      a,
				Store:    a.DB(),
				APIKeys:  a.DB(),
				StoreDir: a.StoreDir(),
				Version:  version,
				Logger:   logger,
			})
			if err != nil {
				return err
			}

			httpServer := &http.Server{
				Addr:              addr,
				Handler:           srv.Handler(),
				ReadHeaderTimeout: 10 * time.Second,
				ReadTimeout:       60 * time.Second,
				WriteTimeout:      5 * time.Minute,
				IdleTimeout:       120 * time.Second,
			}

			// Run the sync loop in the background (option (a) from design
			// notes): the HTTP server needs live data, and flock already
			// prevents conflicting `wacli sync` invocations.
			syncDone := make(chan error, 1)
			if runSync {
				go func() {
					_, err := a.Sync(ctx, appPkg.SyncOptions{
						Mode:          appPkg.SyncModeFollow,
						AllowQR:       false,
						DownloadMedia: downloadMedia,
					})
					syncDone <- err
				}()
			} else {
				// Still connect once so that "send" endpoints work, but
				// don't loop/capture events. Users who want live updates
				// should leave --sync on (default).
				if err := a.Connect(ctx, false, nil); err != nil {
					return fmt.Errorf("connect: %w", err)
				}
			}

			// Start serving. We do this in a goroutine so we can listen for
			// ctx cancellation on the main goroutine and shut down cleanly.
			serveErr := make(chan error, 1)
			go func() {
				fmt.Fprintf(os.Stderr, "wacli API listening on http://%s (PID %d)\n", addr, os.Getpid())
				if tlsCert != "" && tlsKey != "" {
					serveErr <- httpServer.ListenAndServeTLS(tlsCert, tlsKey)
				} else {
					serveErr <- httpServer.ListenAndServe()
				}
			}()

			select {
			case err := <-serveErr:
				if errors.Is(err, http.ErrServerClosed) || err == nil {
					return nil
				}
				return err
			case err := <-syncDone:
				// Sync loop exited unexpectedly; shut the server down.
				shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
				defer cancel()
				_ = httpServer.Shutdown(shutdownCtx)
				if err != nil {
					return fmt.Errorf("sync loop exited: %w", err)
				}
				return nil
			case <-ctx.Done():
				fmt.Fprintln(os.Stderr, "Shutting down API server…")
				shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
				defer cancel()
				_ = httpServer.Shutdown(shutdownCtx)
				return nil
			}
		},
	}

	cmd.Flags().StringVar(&host, "host", "127.0.0.1", "host to bind (use 0.0.0.0 to expose on the network)")
	cmd.Flags().IntVar(&port, "port", 8080, "port to bind")
	cmd.Flags().StringVar(&tlsCert, "tls-cert", "", "TLS certificate file (optional)")
	cmd.Flags().StringVar(&tlsKey, "tls-key", "", "TLS key file (optional)")
	cmd.Flags().BoolVar(&runSync, "sync", true, "run the WhatsApp sync loop in the background (needed for live updates)")
	cmd.Flags().BoolVar(&downloadMedia, "download-media", false, "download media in the background during sync")
	return cmd
}
