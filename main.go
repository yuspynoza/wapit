// Wapit catches the WhatsApp messages an application sends through GoWA, like Mailpit does for email.
package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"wapit/internal/app"
	"wapit/internal/simulator"
	"wapit/internal/store"
	"wapit/internal/webhook"
	"wapit/web"
)

func main() {
	if err := run(); err != nil {
		slog.Error("wapit stopped", "error", err)
		os.Exit(1)
	}
}

func run() error {
	opts, err := options()
	if err != nil {
		return err
	}
	wapit, err := app.New(opts)
	if err != nil {
		return err
	}
	defer wapit.Close()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	listener, err := net.Listen("tcp", net.JoinHostPort(env("APP_HOST", "127.0.0.1"), env("APP_PORT", "3030")))
	if err != nil {
		return err
	}
	server := &http.Server{
		Handler:           wapit,
		ReadHeaderTimeout: 10 * time.Second,
		// Open pages hold a connection for live updates; this ends them on shutdown.
		BaseContext: func(net.Listener) context.Context { return ctx },
	}
	stopped := make(chan error, 1)
	go func() { stopped <- server.Serve(listener) }()
	slog.Info("wapit is ready", "url", "http://"+listener.Addr().String())

	select {
	case err := <-stopped:
		return err
	case <-ctx.Done():
	}
	stop()
	deadline, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := server.Shutdown(deadline); err != nil {
		return errors.Join(err, server.Close())
	}

	return nil
}

func options() (app.Options, error) {
	maxMessages, err1 := number("WAPIT_MAX_MESSAGES", 500)
	attempts, err2 := number("WHATSAPP_WEBHOOK_MAX_ATTEMPTS", 5)
	timeout, err3 := duration("WHATSAPP_WEBHOOK_TIMEOUT", 10*time.Second)
	autoPair, err4 := duration("WAPIT_AUTO_PAIR", 0)
	global := store.Webhook{
		URL: os.Getenv("WHATSAPP_WEBHOOK"), Secret: os.Getenv("WHATSAPP_WEBHOOK_SECRET"), Events: os.Getenv("WHATSAPP_WEBHOOK_EVENTS"),
	}
	err5 := webhook.ValidateURLs(global.URL)
	autoAck := os.Getenv("WAPIT_AUTO_ACK")
	var err6 error
	if autoAck != "" && autoAck != store.StatusDelivered && autoAck != store.StatusRead {
		err6 = fmt.Errorf("WAPIT_AUTO_ACK: use delivered or read, not %q", autoAck)
	}

	return app.Options{
		Store:     store.Options{Path: env("WAPIT_DB", "./data/wapit.db"), MaxMessages: maxMessages},
		BasicAuth: os.Getenv("APP_BASIC_AUTH"),
		Webhook:   webhook.Options{Global: global, Attempts: attempts, RetryDelay: time.Second, Timeout: timeout},
		Simulator: simulator.Options{AutoPair: autoPair, AutoAck: autoAck},
		Pages:     web.Files(),
	}, errors.Join(err1, err2, err3, err4, err5, err6)
}

func env(name, fallback string) string {
	return cmp.Or(os.Getenv(name), fallback)
}

func number(name string, fallback int) (int, error) {
	value := os.Getenv(name)
	if value == "" {
		return fallback, nil
	}
	n, err := strconv.Atoi(value)
	if err != nil || n < 0 {
		return 0, fmt.Errorf("%s: %q is not a number of 0 or more", name, value)
	}

	return n, nil
}

func duration(name string, fallback time.Duration) (time.Duration, error) {
	value := os.Getenv(name)
	if value == "" {
		return fallback, nil
	}
	d, err := time.ParseDuration(value)
	if err != nil || d < 0 {
		return 0, fmt.Errorf("%s: %q is not a duration such as 3s", name, value)
	}

	return d, nil
}
