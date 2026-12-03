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
	"github.com/namansahu2606/helpdesk-ai/internal/ai"
	"github.com/namansahu2606/helpdesk-ai/internal/config"
	"github.com/namansahu2606/helpdesk-ai/internal/database"
	"github.com/namansahu2606/helpdesk-ai/internal/handler"
	"github.com/namansahu2606/helpdesk-ai/internal/logger"
	"github.com/namansahu2606/helpdesk-ai/internal/repository"
	"github.com/namansahu2606/helpdesk-ai/internal/service"
	"github.com/namansahu2606/helpdesk-ai/internal/triage"
	"github.com/namansahu2606/helpdesk-ai/migrations"
	"go.uber.org/zap"
)

// shutdownTimeout is how long running requests and triage runs together get
// to finish after SIGINT/SIGTERM. It stays under Docker's default 10-second
// stop grace period, leaving time to close the database before SIGKILL.
const shutdownTimeout = 8 * time.Second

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
	tickets := repository.NewTicketRepo(db)
	kb := repository.NewKBRepo(db)
	drafts := repository.NewDraftRepo(db)

	// The triage pool runs the agent in the background. Its HTTP client
	// gets the same budget as a whole run, because on a CPU-only machine a
	// single model call can take minutes.
	llm := ai.NewClient(cfg.LLMBaseURL, cfg.LLMAPIKey, cfg.LLMModel)
	llm.HTTP.Timeout = cfg.TriageTimeout
	pool := triage.NewPool(llm, triage.RepoSearcher{Tickets: tickets, KB: kb}, drafts, triage.PoolOptions{
		Workers: cfg.TriageWorkers,
		Timeout: cfg.TriageTimeout,
		Model:   cfg.LLMModel,
		Logger:  log,
	})
	// Tickets left pending by a restart (or a full queue) are queued again.
	if err := pool.Resume(ctx); err != nil {
		log.Error("resume triage", zap.Error(err))
	}

	authSvc := service.NewAuthService(users, cfg.JWTSecret, service.BcryptCost)
	router := handler.NewRouter(handler.RouterConfig{
		Auth:    authSvc,
		Users:   service.NewUserService(users),
		Tickets: service.NewTicketService(tickets, users, pool),
		KB:      service.NewKBService(kb),
		Drafts:  service.NewDraftService(drafts, tickets, pool),
		Stats:   service.NewStatsService(repository.NewStatsRepo(db)),
		Logger:  log,
		Health: handler.HealthChecks{
			Database: sqlDB.PingContext,
			LLM:      llm.Ping,
		},
		CORSOrigins:   cfg.CORSOrigins,
		RateLimit:     cfg.RateLimit,
		AuthRateLimit: cfg.AuthRateLimit,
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

	// 1. Stop taking requests and let running ones finish, so no new
	// tickets are queued after this point.
	var shutdownErr error
	if err := srv.Shutdown(shutdownCtx); err != nil {
		log.Error("graceful shutdown failed, closing connections", zap.Error(err))
		shutdownErr = srv.Close()
	}
	// 2. Stop the triage workers. Runs still going when the deadline hits
	// are cancelled and stay pending; Resume picks them up next start.
	pool.Stop(shutdownCtx)
	log.Info("shutdown complete")
	return shutdownErr
}
