// Command gigafree serves an OpenAI-compatible API in front of GigaChat.
package main

import (
	"context"
	"errors"
	"flag"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"gigafree/internal/api"
	"gigafree/internal/config"
	"gigafree/internal/gateway"
	"gigafree/internal/gigachat"
)

func main() {
	flag.Parse()

	logger := log.New(os.Stdout, "gigafree ", log.LstdFlags|log.Lmsgprefix)

	cfg, err := config.Load()
	if err != nil {
		logger.Fatalf("configuration error: %v", err)
	}

	var gw *gateway.Client
	if cfg.GatewayEnabled() {
		gw = gateway.New(gateway.Options{
			Bases:        cfg.GatewayBases,
			StateDir:     cfg.GatewayState,
			Version:      cfg.GatewayVersion,
			UserAgent:    cfg.UserAgent,
			RequestLimit: cfg.RequestLimit,
			Logger:       logger,
			Debug:        cfg.Debug,
		})
		ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
		if _, err := gw.Token(ctx, false); err != nil {
			logger.Printf("gateway: first registration failed (will retry on demand): %v", err)
		} else if err := gw.Attest(ctx); err != nil {
			logger.Printf("gateway: attest failed (will retry): %v", err)
		} else {
			logger.Printf("gateway: install attested")
		}
		if b, err := gw.FetchBudget(ctx); err == nil && b != nil {
			logger.Printf("gateway: quota budget: %d/%d requests used", b.Used, b.Limit)
		}
		cancel()
	}

	client, err := gigachat.New(gigachat.Options{
		BaseURL:       cfg.BaseURL,
		OAuthURL:      cfg.OAuthURL,
		BasicAuth:     cfg.BasicAuth(),
		Scope:         cfg.Scope,
		UserAgent:     cfg.UserAgent,
		Timeout:       cfg.RequestTimeout,
		UploadTimeout: cfg.UploadTimeout,
		CAFile:        cfg.CAFile,
		Insecure:      cfg.InsecureSkipVerify,
		StaticToken:   cfg.StaticToken,
		ExtraHeaders:  cfg.ExtraHeaders,
		Logger:        logger,
		Debug:         cfg.Debug,
	})
	if err != nil {
		logger.Fatalf("gigachat client: %v", err)
	}
	if gw != nil {
		client.SetGateway(gw.HTTP(), gw.Token)
	}

	srv := api.New(cfg, client, logger)
	if gw != nil {
		srv.EnableGateway(gw)
	}
	httpSrv := &http.Server{
		Addr:              cfg.Addr,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 15 * time.Second,
		IdleTimeout:       120 * time.Second,
	}

	logger.Printf("listening on %s (%s)", cfg.Addr, cfg)
	printAccessBanner(logger, cfg)

	errCh := make(chan error, 1)
	go func() {
		if err := httpSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
	}()

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)
	select {
	case sig := <-stop:
		logger.Printf("received %s, shutting down", sig)
	case err := <-errCh:
		logger.Fatalf("server error: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := httpSrv.Shutdown(ctx); err != nil {
		logger.Printf("shutdown: %v", err)
	}
}
