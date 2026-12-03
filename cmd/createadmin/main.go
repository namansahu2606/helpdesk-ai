// Command createadmin creates the first admin account, or promotes an
// existing account to admin. The public API can only create customers, so
// this is how a new installation gets its first admin:
//
//	ADMIN_PASSWORD='a-long-password' go run ./cmd/createadmin -name "Meera" -email meera@example.com
//
// If ADMIN_PASSWORD is not set, the password is read from the first line of
// standard input, which keeps it out of the shell history.
package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"strings"

	"github.com/namansahu2606/helpdesk-ai/internal/config"
	"github.com/namansahu2606/helpdesk-ai/internal/database"
	"github.com/namansahu2606/helpdesk-ai/internal/model"
	"github.com/namansahu2606/helpdesk-ai/internal/repository"
	"github.com/namansahu2606/helpdesk-ai/internal/service"
	"github.com/namansahu2606/helpdesk-ai/migrations"
	"go.uber.org/zap"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "createadmin:", err)
		os.Exit(1)
	}
}

func run() error {
	name := flag.String("name", "", "admin's display name")
	email := flag.String("email", "", "admin's email (login)")
	flag.Parse()
	if *name == "" || *email == "" {
		flag.Usage()
		return errors.New("-name and -email are required")
	}

	cfg, err := config.Load()
	if err != nil {
		return err
	}
	ctx := context.Background()
	log := zap.NewNop()

	db, err := database.Connect(ctx, cfg.DatabaseURL, log)
	if err != nil {
		return err
	}
	if err := database.Migrate(ctx, db, migrations.Files, log); err != nil {
		return err
	}

	users := repository.NewUserRepo(db)
	existing, err := users.FindByEmail(ctx, strings.ToLower(strings.TrimSpace(*email)))
	switch {
	case err == nil:
		// The account exists: promote it, and leave its password alone.
		if err := users.SetRole(ctx, existing.ID, model.RoleAdmin); err != nil {
			return err
		}
		fmt.Printf("promoted user %d (%s) to admin\n", existing.ID, existing.Email)
		return nil
	case !errors.Is(err, repository.ErrNotFound):
		return err
	}

	password, err := readPassword()
	if err != nil {
		return err
	}
	auth := service.NewAuthService(users, cfg.JWTSecret, service.BcryptCost)
	user, err := auth.CreateUser(ctx, *name, *email, password, model.RoleAdmin)
	if err != nil {
		return err
	}
	fmt.Printf("created admin %d (%s)\n", user.ID, user.Email)
	return nil
}

func readPassword() (string, error) {
	if p := os.Getenv("ADMIN_PASSWORD"); p != "" {
		return p, nil
	}
	fmt.Fprint(os.Stderr, "password: ")
	line, err := bufio.NewReader(os.Stdin).ReadString('\n')
	if err != nil && line == "" {
		return "", fmt.Errorf("read password: %w", err)
	}
	return strings.TrimRight(line, "\r\n"), nil
}
