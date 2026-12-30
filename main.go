package main

import (
	"context"
	"errors"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"
)

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	addr := os.Getenv("NOTES_ADDR")
	if addr == "" {
		addr = "127.0.0.1:8080"
	}
	dbPath := os.Getenv("NOTES_DB")
	if dbPath == "" {
		dbPath = "data/qingjian.db"
	}

	store, err := openStore(dbPath)
	if err != nil {
		return err
	}
	defer store.Close()

	app, err := newApp(store, os.Getenv("NOTES_SECURE_COOKIE") == "1")
	if err != nil {
		return err
	}
	server := &http.Server{
		Addr:              addr,
		Handler:           app.routes(),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      20 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	serverDone := make(chan error, 1)
	go func() {
		log.Printf("青笺正在监听 http://%s", addr)
		serverDone <- server.ListenAndServe()
	}()

	select {
	case err := <-serverDone:
		return err
	case <-ctx.Done():
		stop()
		shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := server.Shutdown(shutdown); err != nil {
			return err
		}
		err := <-serverDone
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	}
}
