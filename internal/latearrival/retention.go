package latearrival

import (
	"context"
	"log"
	"os"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// retentionDays is how long a guest's shared location is kept. Override with
// LATE_LOCATION_RETENTION_DAYS; the default is 30.
func retentionDays() int {
	if v, err := strconv.Atoi(os.Getenv("LATE_LOCATION_RETENTION_DAYS")); err == nil && v > 0 {
		return v
	}
	return 30
}

// StartRetention wipes old location snapshots: once an update is older than the
// retention period its latitude/longitude are cleared. The reason and expected
// arrival are kept. Runs at startup and every 6 hours; safe on several instances.
func StartRetention(ctx context.Context, db *pgxpool.Pool) {
	go func() {
		wipe(ctx, db)
		ticker := time.NewTicker(6 * time.Hour)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				wipe(ctx, db)
			}
		}
	}()
}

func wipe(ctx context.Context, db *pgxpool.Pool) {
	tag, err := db.Exec(ctx, `
UPDATE late_arrivals SET latitude = NULL, longitude = NULL
WHERE (latitude IS NOT NULL OR longitude IS NOT NULL)
  AND created_at < NOW() - make_interval(days => $1::int)`, retentionDays())
	if err != nil {
		log.Printf("late arrival retention: failed: %v", err)
		return
	}
	if n := tag.RowsAffected(); n > 0 {
		log.Printf("late arrival retention: cleared location from %d old update(s)", n)
	}
}
