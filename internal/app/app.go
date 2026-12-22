// Package app puts Wapit's parts together behind one HTTP handler.
package app

import (
	"context"
	"io/fs"
	"net/http"
	"time"

	"wapit/internal/gowa"
	"wapit/internal/inbox"
	"wapit/internal/simulator"
	"wapit/internal/store"
	"wapit/internal/webhook"
)

type Options struct {
	Store     store.Options
	BasicAuth string
	Webhook   webhook.Options
	Simulator simulator.Options
	// Pages are the built files of the web folder.
	Pages fs.FS
}

type App struct {
	http.Handler
	store     *store.Store
	webhooks  *webhook.Sender
	simulator *simulator.Simulator
}

func New(opts Options) (*App, error) {
	st, err := store.Open(opts.Store)
	if err != nil {
		return nil, err
	}
	if err := st.AbandonDeliveries(context.Background()); err != nil {
		_ = st.Close()
		return nil, err
	}
	opts.Webhook.Attempts = max(opts.Webhook.Attempts, 1)
	if opts.Webhook.Timeout <= 0 {
		opts.Webhook.Timeout = 10 * time.Second
	}
	webhooks := webhook.NewSender(st, opts.Webhook)
	sim := simulator.New(st, webhooks, opts.Simulator)

	mux := http.NewServeMux()
	gowa.New(st, sim, opts.BasicAuth).Register(mux)
	inbox.New(st, sim, webhooks).Register(mux)
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, _ *http.Request) {
		page, err := fs.ReadFile(opts.Pages, "index.html")
		if err != nil {
			http.Error(w, "The pages are not built yet. Run: make web", http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("X-Frame-Options", "DENY")
		_, _ = w.Write(page)
	})
	assets := http.FileServerFS(opts.Pages)
	mux.HandleFunc("GET /assets/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		assets.ServeHTTP(w, r)
	})

	return &App{Handler: http.NewCrossOriginProtection().Handler(mux), store: st, webhooks: webhooks, simulator: sim}, nil
}

// Close stops the background work before it closes the database that the work writes to.
func (a *App) Close() error {
	a.simulator.Close()
	a.webhooks.Close()

	return a.store.Close()
}
