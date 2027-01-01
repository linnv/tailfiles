package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"
)

const version = "0.2.0"

func main() {
	home, _ := os.UserHomeDir()
	defaultRoots := "/tmp"
	if home != "" {
		defaultRoots = home + ",/tmp"
	}
	listen := flag.String("listen", "127.0.0.1:8788", "TCP address to listen on (use your Tailscale IP or 127.0.0.1)")
	roots := flag.String("roots", defaultRoots, "comma-separated directories allowed in the browser")
	showVersion := flag.Bool("version", false, "print version and exit")
	flag.Parse()

	if *showVersion {
		fmt.Println("tailfiles " + version)
		return
	}

	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo}))
	slog.SetDefault(logger)

	rootList := make([]string, 0, 2)
	for _, item := range strings.Split(*roots, ",") {
		if trimmed := strings.TrimSpace(item); trimmed != "" {
			rootList = append(rootList, trimmed)
		}
	}
	browser, err := NewBrowser(rootList)
	if err != nil {
		logger.Error("invalid roots", "error", err)
		os.Exit(1)
	}

	listener, err := net.Listen("tcp", *listen)
	if err != nil {
		logger.Error("listen failed", "addr", *listen, "error", err)
		os.Exit(1)
	}

	handler := NewServer(browser, logger)
	server := &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
	}

	logger.Info("tailfiles listening", "addr", listener.Addr().String(), "roots", browser.Roots())

	serveErr := make(chan error, 1)
	go func() {
		err := server.Serve(listener)
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			serveErr <- err
			return
		}
		serveErr <- nil
	}()

	signals := make(chan os.Signal, 1)
	signal.Notify(signals, syscall.SIGINT, syscall.SIGTERM)

	select {
	case err := <-serveErr:
		if err != nil {
			logger.Error("server failed", "error", err)
			os.Exit(1)
		}
	case sig := <-signals:
		logger.Info("shutting down", "signal", sig.String())
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := server.Shutdown(ctx); err != nil {
			logger.Error("shutdown failed", "error", err)
			os.Exit(1)
		}
		<-serveErr
	}
}
