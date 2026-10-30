package stayclose

import (
	"context"
	"log"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/kumbh/capsule-booking/internal/stay"
)

const interval = 10 * time.Minute

// Start closes out finished stays: a confirmed booking whose check-out date is
// before today (IST) becomes "completed", so it moves from Active to Past in the
// app. It runs once at startup and then every few minutes; the UPDATE is
// idempotent, so several server instances can run it safely.
func Start(ctx context.Context, db *pgxpool.Pool) {
	go func() {
		sweep(ctx, db)
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				sweep(ctx, db)
			}
		}
	}()
}

func sweep(ctx context.Context, db *pgxpool.Pool) {
	today := time.Now().In(stay.IST).Format("2006-01-02")
	tag, err := db.Exec(ctx, `
UPDATE bookings SET status = 'completed', updated_at = NOW()
WHERE status = 'confirmed' AND check_out_date < $1::text::date`, today)
	if err != nil {
		log.Printf("stay close: sweep failed: %v", err)
		return
	}
	if n := tag.RowsAffected(); n > 0 {
		log.Printf("stay close: marked %d finished stay(s) completed", n)
	}
}
