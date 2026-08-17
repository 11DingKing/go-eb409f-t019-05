// Command microgrid-dispatch starts the county-level microgrid dispatch
// service. It seeds domain data on first boot, starts the background worker
// for inspection scheduling and deadline monitoring, and serves the HTTP API.
package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"microgrid-dispatch/internal/config"
	"microgrid-dispatch/internal/httpapi"
	"microgrid-dispatch/internal/service"
	"microgrid-dispatch/internal/worker"
)

func main() {
	cfgPath := os.Getenv("MG_CONFIG_FILE")
	if cfgPath == "" {
		cfgPath = "config.json"
	}
	cfg, err := config.Load(cfgPath)
	if err != nil {
		log.Fatalf("load config: %v", err)
	}
	svc, err := service.New(cfg)
	if err != nil {
		log.Fatalf("init service: %v", err)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	w := worker.New(svc, cfg)
	go w.Run(ctx)

	srv := httpapi.New(svc)
	addr := fmt.Sprintf(":%d", cfg.Port)
	httpServer := &http.Server{Addr: addr, Handler: srv.Handler()}

	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = httpServer.Shutdown(shutdownCtx)
	}()

	log.Printf("microgrid-dispatch listening on %s", addr)
	if err := httpServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Fatalf("server error: %v", err)
	}
}
