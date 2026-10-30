package database

import (
	"context"
	"fmt"
	"log"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/kumbh/capsule-booking/internal/config"
)

var Pool *pgxpool.Pool

func Connect() {
	dsn := fmt.Sprintf(
		"host=%s port=%s user=%s password=%s dbname=%s sslmode=%s pool_max_conns=20 pool_min_conns=2",
		config.App.DBHost,
		config.App.DBPort,
		config.App.DBUser,
		config.App.DBPassword,
		config.App.DBName,
		config.App.DBSSLMode,
	)

	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		log.Fatalf("Failed to parse DB config: %v", err)
	}

	cfg.MaxConnLifetime = 30 * time.Minute
	cfg.MaxConnIdleTime = 5 * time.Minute

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	Pool, err = pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		log.Fatalf("Failed to connect to database: %v", err)
	}

	if err = Pool.Ping(ctx); err != nil {
		log.Fatalf("Database ping failed: %v", err)
	}

	log.Println("✅ Connected to PostgreSQL")

	VerifySchema()
}

// schemaCheck maps a migration file to something it creates. Deploying the
// binary without running migrations produces confusing runtime failures deep
// inside a request ("Failed to compute refund"); this turns that into one loud
// line at startup naming the file to run.
type schemaCheck struct {
	migration string
	table     string
	column    string // empty means "check the table exists"
	breaks    string
}

var schemaChecks = []schemaCheck{
	{"004_refunds.sql", "refunds", "", "booking cancellation and all refunds"},
	{"004_refunds.sql", "payments", "refunded_amount", "refund preview and cancellation"},
	{"004_refunds.sql", "bookings", "cancelled_at", "booking cancellation"},
	{"005_admin_panel.sql", "bookings", "checked_in_at", "admin bookings list and QR check-in"},
	{"005_admin_panel.sql", "users", "passport_reject_note", "admin passport review"},
	{"018_booking_groups.sql", "bookings", "group_id", "multi-room bookings (Rooms & Guests)"},
	{"025_child_charges.sql", "bookings", "children_under5", "viewing/creating any booking"},
}

// VerifySchema warns about migrations the running binary needs but the database
// does not have. It never aborts startup — a partially migrated database still
// serves most traffic, and refusing to boot would be worse than a warning.
func VerifySchema() {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	missing := map[string][]string{}

	for _, c := range schemaChecks {
		var exists bool
		var err error

		if c.column == "" {
			err = Pool.QueryRow(ctx, `
				SELECT EXISTS (SELECT 1 FROM information_schema.tables
				               WHERE table_schema='public' AND table_name=$1)`,
				c.table).Scan(&exists)
		} else {
			err = Pool.QueryRow(ctx, `
				SELECT EXISTS (SELECT 1 FROM information_schema.columns
				               WHERE table_schema='public' AND table_name=$1 AND column_name=$2)`,
				c.table, c.column).Scan(&exists)
		}
		if err != nil || exists {
			continue
		}

		what := c.table
		if c.column != "" {
			what = c.table + "." + c.column
		}
		missing[c.migration] = append(missing[c.migration],
			fmt.Sprintf("%s (breaks %s)", what, c.breaks))
	}

	if len(missing) == 0 {
		log.Println("✅ Database schema is up to date")
		return
	}

	log.Println("╔══════════════════════════════════════════════════════════════")
	log.Println("║ ⚠  DATABASE SCHEMA IS OUT OF DATE — RUN THE MIGRATIONS")
	for file, items := range missing {
		log.Printf("║   migrations/%s", file)
		for _, item := range items {
			log.Printf("║      missing: %s", item)
		}
	}
	log.Println("║ Run:  psql -h <host> -U <user> -d <db> -f migrations/<file>")
	log.Println("╚══════════════════════════════════════════════════════════════")
}

func Close() {
	if Pool != nil {
		Pool.Close()
		log.Println("Database connection closed")
	}
}
