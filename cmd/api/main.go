// Command api runs the HelpDesk AI HTTP API.
package main

import (
	"context"
	"errors"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/namansahu2606/helpdesk-ai/internal/config"
	"github.com/namansahu2606/helpdesk-ai/internal/database"
	"github.com/namansahu2606/helpdesk-ai/internal/handler"
	"github.com/namansahu2606/helpdesk-ai/internal/logger"
	"github.com/namansahu2606/helpdesk-ai/internal/repository"
	"github.com/namansahu2606/helpdesk-ai/internal/service"
	"github.com/namansahu2606/helpdesk-ai/migrations"
	"go.uber.org/zap"
)

// shutdownTimeout is how long running requests get to finish after
// SIGINT/SIGTERM before their connections are closed.
const shutdownTimeout = 10 * time.Second

func main() {
	if err := run(); err != nil {
		os.Exit(1)
	}
}

// run wires everything together. It is separate from main so deferred
// cleanup (closing the database, flushing logs) runs before the exit code
// is set.
func run() error {
	cfg, cfgErr := config.Load()

	// The logger is built even when the config is invalid, so the
	// configuration error itself is logged in the usual format.
	log, err := logger.New(cfg.AppEnv, cfg.LogLevel)
	if err != nil {
		return err
	}
	defer func() { _ = log.Sync() }()
	if cfgErr != nil {
		log.Error("invalid configuration", zap.Error(cfgErr))
		return cfgErr
	}
	log = log.With(zap.String("env", cfg.AppEnv))

	if cfg.LogLevel != "debug" {
		gin.SetMode(gin.ReleaseMode)
	}

	// Stop on Ctrl+C (SIGINT) or SIGTERM (docker stop, Kubernetes).
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	db, err := database.Connect(ctx, cfg.DatabaseURL, log)
	if err != nil {
		log.Error("connect to database", zap.Error(err))
		return err
	}
	sqlDB, err := db.DB()
	if err != nil {
		log.Error("get database handle", zap.Error(err))
		return err
	}
	defer sqlDB.Close()

	if err := database.Migrate(ctx, db, migrations.Files, log); err != nil {
		log.Error("migrate", zap.Error(err))
		return err
	}

	users := repository.NewUserRepo(db)
	authSvc := service.NewAuthService(users, cfg.JWTSecret, service.BcryptCost)
	userSvc := service.NewUserService(users)
	ticketSvc := service.NewTicketService(repository.NewTicketRepo(db), users, nil)

	router := handler.NewRouter(handler.RouterConfig{
		Auth:    authSvc,
		Users:   userSvc,
		Tickets: ticketSvc,
		KB:      service.NewKBService(repository.NewKBRepo(db)),
		Logger:  log,
	})

	// An explicit http.Server (instead of router.Run) is what makes a
	// graceful Shutdown possible.
	srv := &http.Server{
		Addr:              ":" + cfg.Port,
		Handler:           router,
		ReadHeaderTimeout: 10 * time.Second,
	}

	serverErr := make(chan error, 1)
	go func() {
		log.Info("listening", zap.String("addr", srv.Addr))
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			serverErr <- err
		}
		close(serverErr)
	}()

	select {
	case err := <-serverErr:
		if err != nil {
			log.Error("server failed", zap.Error(err))
			return err
		}
	case <-ctx.Done():
	}
	stop()

	log.Info("shutting down", zap.Duration("timeout", shutdownTimeout))
	shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		log.Error("graceful shutdown failed, closing connections", zap.Error(err))
		return srv.Close()
	}
	log.Info("shutdown complete")
	return nil
}
