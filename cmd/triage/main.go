// Command triage runs the AI triage agent on one ticket and prints the
// result. It does not save anything, so it is safe to run against real data
// while trying out prompts or models.
//
//	go run ./cmd/triage -id 1
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"time"

	"github.com/namansahu2606/helpdesk-ai/internal/ai"
	"github.com/namansahu2606/helpdesk-ai/internal/config"
	"github.com/namansahu2606/helpdesk-ai/internal/database"
	"github.com/namansahu2606/helpdesk-ai/internal/logger"
	"github.com/namansahu2606/helpdesk-ai/internal/repository"
	"github.com/namansahu2606/helpdesk-ai/internal/triage"
	"github.com/namansahu2606/helpdesk-ai/migrations"
)

func main() {
	id := flag.Uint("id", 0, "ticket ID to triage")
	timeout := flag.Duration("timeout", 90*time.Second, "time budget for the whole run")
	verbose := flag.Bool("v", false, "print the whole conversation with the model")
	flag.Parse()
	if *id == 0 {
		fmt.Fprintln(os.Stderr, "usage: triage -id <ticket id> [-timeout 90s]")
		os.Exit(2)
	}
	if err := run(uint(*id), *timeout, *verbose); err != nil {
		fmt.Fprintln(os.Stderr, "triage:", err)
		os.Exit(1)
	}
}

func run(id uint, timeout time.Duration, verbose bool) error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	// Only warnings and errors: the printed result should not be buried
	// in query logs.
	log, err := logger.New(cfg.AppEnv, "warn")
	if err != nil {
		return err
	}
	defer func() { _ = log.Sync() }()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	db, err := database.Connect(ctx, cfg.DatabaseURL, log)
	if err != nil {
		return err
	}
	if sqlDB, err := db.DB(); err == nil {
		defer sqlDB.Close()
	}
	if err := database.Migrate(ctx, db, migrations.Files, log); err != nil {
		return err
	}

	tickets := repository.NewTicketRepo(db)
	t, err := tickets.FindByID(ctx, id)
	if errors.Is(err, repository.ErrNotFound) {
		return fmt.Errorf("ticket %d not found", id)
	}
	if err != nil {
		return err
	}

	fmt.Printf("Ticket #%d: %s\nModel: %s at %s\n\n", t.ID, t.Subject, cfg.LLMModel, cfg.LLMBaseURL)

	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	start := time.Now()
	client := ai.NewClient(cfg.LLMBaseURL, cfg.LLMAPIKey, cfg.LLMModel)
	// On a CPU-only machine a single model call can exceed the client's
	// default per-request timeout, so -timeout covers both.
	client.HTTP.Timeout = timeout
	res, err := triage.Run(runCtx, client, triage.RepoSearcher{Tickets: tickets, KB: repository.NewKBRepo(db)}, t)
	elapsed := time.Since(start).Round(time.Millisecond)
	if verbose {
		printTranscript(res.Transcript)
	}
	if err != nil {
		return fmt.Errorf("%w (after %d steps, %s)", err, res.Steps, elapsed)
	}

	fmt.Printf("Category: %s\nPriority: %s\nSummary:  %s\nSteps:    %d (%s)\n\nDraft reply:\n%s\n",
		res.Category, res.Priority, res.Summary, res.Steps, elapsed, res.Reply)
	return nil
}

// printTranscript shows each message after the system prompt, with tool
// calls and their arguments.
func printTranscript(msgs []ai.Message) {
	fmt.Println("--- conversation ---")
	for _, m := range msgs {
		if m.Role == "system" {
			continue
		}
		if m.Content != "" {
			fmt.Printf("[%s] %s\n", m.Role, m.Content)
		}
		for _, c := range m.ToolCalls {
			fmt.Printf("[%s] calls %s %s\n", m.Role, c.Function.Name, c.Function.Arguments)
		}
	}
	fmt.Println("--------------------")
}
