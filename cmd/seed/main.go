// Command seed loads demo data: one admin, two staff, two customers, eight
// knowledge-base articles and ten resolved tickets with replies. The
// resolved tickets matter: without them search_similar_tickets has nothing
// to find and the agent's drafts are much weaker.
//
// It is safe to run more than once: existing users, articles and tickets
// (matched by email, title and subject) are left alone.
//
//	SEED_PASSWORD=... go run ./cmd/seed
package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/namansahu2606/helpdesk-ai/internal/config"
	"github.com/namansahu2606/helpdesk-ai/internal/database"
	"github.com/namansahu2606/helpdesk-ai/internal/logger"
	"github.com/namansahu2606/helpdesk-ai/internal/model"
	"github.com/namansahu2606/helpdesk-ai/internal/repository"
	"github.com/namansahu2606/helpdesk-ai/internal/service"
	"github.com/namansahu2606/helpdesk-ai/migrations"
	"gorm.io/gorm"
)

// defaultPassword is only for local demos; production requires
// SEED_PASSWORD so no well-known password ever reaches a real deployment.
const defaultPassword = "helpdesk-demo-2026"

var users = []struct{ name, email, role string }{
	{"Meera", "meera@example.com", model.RoleAdmin},
	{"Ravi", "ravi@example.com", model.RoleStaff},
	{"Priya", "priya@example.com", model.RoleStaff},
	{"Asha", "asha@example.com", model.RoleCustomer},
	{"Kiran", "kiran@example.com", model.RoleCustomer},
}

var articles = []struct{ title, body string }{
	{"Resetting your password",
		"Use the Forgot password link on the login page and enter the email on your account. The reset email usually arrives within 10 minutes; ask the customer to check spam and promotions folders. Reset links expire after 1 hour and only the newest link works. Staff can resend the link from the admin console but must never set or read a customer's password."},
	{"Reset email not arriving",
		"If no reset email arrives after 10 minutes: confirm the email address on the account, check spam, and check whether the customer's mail server blocks noreply@helpdesk.example. Corporate mail filters are the most common cause. Staff can resend once; if it still fails, escalate to the technical team with the customer's domain."},
	{"Refunds and duplicate charges",
		"Duplicate charges for the same invoice are refunded automatically within 5-7 business days once billing confirms them. Ask for the invoice number and the last four digits of the card, never the full card number. Refunds for unused time on annual plans are prorated and need approval from billing; do not promise them in a first reply."},
	{"Changing or cancelling your plan",
		"Plans can be upgraded at any time from Settings > Billing and the difference is charged immediately. Downgrades and cancellations take effect at the end of the current billing period; the customer keeps access until then. There is no fee for cancelling."},
	{"Updating billing details and invoices",
		"Customers update their card and billing address under Settings > Billing. Invoices are emailed on the billing date and can be downloaded as PDF from the same page. A company name or tax ID added to the billing details appears on all future invoices, not past ones."},
	{"Two-factor authentication",
		"Two-factor authentication is turned on under Settings > Security with any authenticator app. Customers who lose their device can use one of their backup codes. If they have no backup codes, identity must be verified by the account team before 2FA is reset; frontline staff cannot reset it."},
	{"App is slow or not loading",
		"First check the status page for incidents. Then ask the customer to clear the browser cache, try a private window and disable extensions. Collect the browser and version, the time it happened and a screenshot of any error. Slowness affecting many customers at once is an incident and should be raised as urgent."},
	{"Exporting your data",
		"Account owners can export all their data as CSV from Settings > Data. Exports of large accounts are prepared in the background and a download link is emailed within an hour. Links are valid for 24 hours. Staff cannot export data on a customer's behalf."},
}

type seedTicket struct {
	customer           string
	subject, body      string
	category, priority string
	staff, reply       string
	thanks             string
	daysAgo            int
}

var tickets = []seedTicket{
	{"Asha", "Password reset email never arrives", "I requested a password reset three times but no email arrived. I cannot log in.", "account", "high",
		"Ravi", "Hi Asha, sorry about that. Our emails were being filtered by your company's mail server. I have resent the link to your personal address on file; it is valid for 1 hour.", "Got it, thanks!", 30},
	{"Kiran", "Charged twice this month", "My card was charged twice for the March invoice. Please refund one of them.", "billing", "high",
		"Priya", "Hi Kiran, you are right, we confirmed a duplicate charge on invoice INV-1042. The duplicate has been refunded and will show on your card within 5-7 business days.", "", 28},
	{"Asha", "How do I download my invoices?", "Where can I find PDF invoices for the last year for our accountant?", "billing", "low",
		"Ravi", "Hi Asha, every invoice can be downloaded as a PDF from Settings > Billing > Invoices. If you add your company name there it will appear on future invoices too.", "", 25},
	{"Kiran", "Dashboard takes a minute to load", "Since yesterday the dashboard takes about a minute to load on Chrome.", "technical", "medium",
		"Ravi", "Hi Kiran, thanks for the details. A browser extension was blocking one of our scripts. Disabling it, or allowing our domain in it, fixes the load time. Let us know if it comes back.", "Disabling the ad blocker fixed it.", 22},
	{"Asha", "Lost phone with authenticator app", "I lost my phone and cannot get past two-factor authentication.", "account", "high",
		"Priya", "Hi Asha, you can sign in with one of the backup codes you saved when turning on 2FA. If you do not have them, reply here and our account team will verify your identity and reset 2FA.", "", 20},
	{"Kiran", "Downgrade to the basic plan", "We want to move from Pro to Basic. Will we lose access straight away?", "billing", "low",
		"Ravi", "Hi Kiran, no: a downgrade takes effect at the end of your current billing period, and you keep Pro features until then. You can schedule it from Settings > Billing.", "", 18},
	{"Asha", "Export all our data", "We need a full export of our account data for an audit.", "other", "medium",
		"Priya", "Hi Asha, the account owner can export everything as CSV from Settings > Data. For an account your size the download link is emailed within an hour and stays valid for 24 hours.", "", 15},
	{"Kiran", "Cannot log in after changing email", "I changed my email address and now the login says my password is wrong.", "account", "medium",
		"Ravi", "Hi Kiran, after an email change you sign in with the new address; your password stays the same. If it still fails, use Forgot password with the new address.", "Worked with the new address.", 12},
	{"Asha", "Error 500 when saving settings", "Saving the notification settings shows 'Something went wrong' every time.", "technical", "high",
		"Priya", "Hi Asha, this was a bug in our settings page and a fix was released this morning. Please refresh the page and try again; your settings will now save.", "", 8},
	{"Kiran", "Add our VAT number to invoices", "Can you add our VAT number to invoices?", "billing", "low",
		"Ravi", "Hi Kiran, you can add your VAT number under Settings > Billing > Billing details. It appears on every invoice from the next billing date; past invoices cannot be changed.", "", 5},
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "seed:", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	password := os.Getenv("SEED_PASSWORD")
	if password == "" {
		if cfg.AppEnv == "production" {
			return errors.New("set SEED_PASSWORD: the default demo password is not allowed in production")
		}
		password = defaultPassword
	}

	log, err := logger.New(cfg.AppEnv, "warn")
	if err != nil {
		return err
	}
	ctx := context.Background()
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

	ids, err := seedUsers(ctx, db, password)
	if err != nil {
		return err
	}
	nArticles, err := seedArticles(ctx, db)
	if err != nil {
		return err
	}
	nTickets, err := seedTickets(ctx, db, ids)
	if err != nil {
		return err
	}

	fmt.Printf("Seeded %d new articles and %d new resolved tickets.\n\n", nArticles, nTickets)
	fmt.Println("Accounts (password: " + passwordHint(password) + "):")
	for _, u := range users {
		fmt.Printf("  %-8s %-20s %s\n", u.role, u.email, u.name)
	}
	return nil
}

// passwordHint prints the demo password, but never a custom one.
func passwordHint(password string) string {
	if password == defaultPassword {
		return defaultPassword
	}
	return "from SEED_PASSWORD"
}

// seedUsers creates missing users and returns everyone's ID by name.
func seedUsers(ctx context.Context, db *gorm.DB, password string) (map[string]uint, error) {
	repo := repository.NewUserRepo(db)
	auth := service.NewAuthService(repo, "seed-command-does-not-issue-tokens-0123456789", service.BcryptCost)
	ids := map[string]uint{}
	for _, u := range users {
		existing, err := repo.FindByEmail(ctx, u.email)
		if err == nil {
			ids[u.name] = existing.ID
			continue
		}
		if !errors.Is(err, repository.ErrNotFound) {
			return nil, err
		}
		created, err := auth.CreateUser(ctx, u.name, u.email, password, u.role)
		if err != nil {
			return nil, fmt.Errorf("create %s: %w", u.email, err)
		}
		ids[u.name] = created.ID
	}
	return ids, nil
}

func seedArticles(ctx context.Context, db *gorm.DB) (int, error) {
	n := 0
	for _, a := range articles {
		var count int64
		if err := db.WithContext(ctx).Model(&model.KBArticle{}).Where("title = ?", a.title).Count(&count).Error; err != nil {
			return n, err
		}
		if count > 0 {
			continue
		}
		if err := db.WithContext(ctx).Create(&model.KBArticle{Title: a.title, Body: a.body, UpdatedAt: time.Now()}).Error; err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}

// seedTickets adds the resolved tickets, each with the customer's message
// as the body, a staff answer and sometimes a thank-you. They are marked
// triage done so the worker pool does not triage history.
func seedTickets(ctx context.Context, db *gorm.DB, ids map[string]uint) (int, error) {
	n := 0
	now := time.Now()
	for _, s := range tickets {
		var count int64
		if err := db.WithContext(ctx).Model(&model.Ticket{}).
			Where("subject = ? AND customer_id = ?", s.subject, ids[s.customer]).Count(&count).Error; err != nil {
			return n, err
		}
		if count > 0 {
			continue
		}

		created := now.AddDate(0, 0, -s.daysAgo)
		replied := created.Add(47 * time.Minute)
		resolved := created.Add(26 * time.Hour)
		err := db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			t := model.Ticket{
				Subject: s.subject, Body: s.body, Status: model.StatusResolved,
				Category: s.category, Priority: s.priority, CustomerID: ids[s.customer],
				TriageStatus: model.TriageDone, CreatedAt: created, UpdatedAt: resolved,
				FirstReplyAt: &replied, ResolvedAt: &resolved,
			}
			if err := tx.Create(&t).Error; err != nil {
				return err
			}
			msgs := []model.Message{{TicketID: t.ID, AuthorID: ids[s.staff], Body: s.reply, CreatedAt: replied}}
			if s.thanks != "" {
				msgs = append(msgs, model.Message{TicketID: t.ID, AuthorID: ids[s.customer], Body: s.thanks, CreatedAt: replied.Add(2 * time.Hour)})
			}
			return tx.Create(&msgs).Error
		})
		if err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}
