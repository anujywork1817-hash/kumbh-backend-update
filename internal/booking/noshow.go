package booking

import (
	"context"
	"fmt"
	"os"
	"time"

	"github.com/kumbh/capsule-booking/internal/mailer"
	"github.com/kumbh/capsule-booking/internal/notify"
)

// Times are IST on the check-in date. Override with NOSHOW_WARN_AT /
// NOSHOW_CANCEL_AT ("HH:MM") for testing.
func noShowTimes() (warn, cancel string) {
	pick := func(env, def string) string {
		v := os.Getenv(env)
		if _, err := time.Parse("15:04", v); err != nil {
			return def
		}
		return v
	}
	return pick("NOSHOW_WARN_AT", "12:00"), pick("NOSHOW_CANCEL_AT", "13:00")
}

type noShowRow struct {
	userID, ref, name, email, tent string
	checkIn, checkOut              time.Time
}

func (h *Handler) runNoShowSweep(ctx context.Context) {
	h.sendNoShowWarnings(ctx)
	h.cancelNoShows(ctx)
}

func (h *Handler) collectNoShow(ctx context.Context, query string) []noShowRow {
	rows, err := h.db.Query(ctx, query)
	if err != nil {
		fmt.Printf("No-show sweep failed: %v\n", err)
		return nil
	}
	defer rows.Close()
	var out []noShowRow
	for rows.Next() {
		var r noShowRow
		if rows.Scan(&r.userID, &r.ref, &r.name, &r.email, &r.tent, &r.checkIn, &r.checkOut) == nil {
			out = append(out, r)
		}
	}
	return out
}

// Warn: confirmed, not checked in, not on hold, check-in is today, warn time passed.
func (h *Handler) sendNoShowWarnings(ctx context.Context) {
	warnAt, cancelAt := noShowTimes()
	due := h.collectNoShow(ctx, fmt.Sprintf(`
WITH w AS (
UPDATE bookings SET noshow_notice_sent_at = NOW(), updated_at = NOW()
WHERE status = 'confirmed' AND checked_in_at IS NULL AND noshow_hold = false
  AND noshow_notice_sent_at IS NULL
  AND check_in_date = (NOW() AT TIME ZONE 'Asia/Kolkata')::date
  AND (check_in_date + TIME '%s') AT TIME ZONE 'Asia/Kolkata' <= NOW()
RETURNING user_id, booking_ref, tent_id, check_in_date, check_out_date
)
SELECT w.user_id::text, w.booking_ref, u.name, u.email, t.tent_number, w.check_in_date, w.check_out_date
FROM w JOIN users u ON u.id = w.user_id JOIN tents t ON t.id = w.tent_id`, warnAt))

	for _, r := range due {
		r := r
		notify.SendToUser(h.db, r.userID,
			"You have not arrived at your tent",
			fmt.Sprintf("Booking %s: per our terms and conditions you are not at your tent on time and have not responded, so we will cancel your booking at %s unless you contact us.", r.ref, cancelAt),
			"booking")
		go func() {
			if r.email == "" {
				return
			}
			err := h.mailer.SendNoShowWarning(r.email, mailer.NoShowEmailData{
				GuestName:  r.name,
				BookingRef: r.ref,
				TentName:   r.tent,
				CheckIn:    r.checkIn.Format("02 Jan 2006"),
				CancelBy:   cancelAt + " IST",
			})
			if err != nil {
				fmt.Printf("No-show warning email failed for %s: %v\n", r.email, err)
			}
		}()
		fmt.Printf("No-show warning sent for booking %s\n", r.ref)
	}
}

// Cancel: warned at least 30 minutes ago, still not checked in, cancel time passed.
func (h *Handler) cancelNoShows(ctx context.Context) {
	_, cancelAt := noShowTimes()
	gone := h.collectNoShow(ctx, fmt.Sprintf(`
WITH c AS (
UPDATE bookings
SET status = 'cancelled', cancelled_at = NOW(), updated_at = NOW(),
    cancellation_reason = 'No-show: guest did not arrive or respond'
WHERE status = 'confirmed' AND checked_in_at IS NULL AND noshow_hold = false
  AND noshow_notice_sent_at IS NOT NULL
  AND noshow_notice_sent_at <= NOW() - INTERVAL '30 minutes'
  AND check_in_date = (NOW() AT TIME ZONE 'Asia/Kolkata')::date
  AND (check_in_date + TIME '%s') AT TIME ZONE 'Asia/Kolkata' <= NOW()
RETURNING user_id, booking_ref, tent_id, check_in_date, check_out_date
)
SELECT c.user_id::text, c.booking_ref, u.name, u.email, t.tent_number, c.check_in_date, c.check_out_date
FROM c JOIN users u ON u.id = c.user_id JOIN tents t ON t.id = c.tent_id`, cancelAt))

	for _, r := range gone {
		r := r
		notify.SendToUser(h.db, r.userID, "Booking cancelled",
			fmt.Sprintf("Your booking %s was cancelled because you did not arrive or respond.", r.ref), "booking")
		go func() {
			if r.email == "" {
				return
			}
			err := h.mailer.SendCancellation(r.email, mailer.CancellationEmailData{
				GuestName:  r.name,
				BookingRef: r.ref,
				TentName:   r.tent,
				CheckIn:    r.checkIn.Format("02 Jan 2006"),
				CheckOut:   r.checkOut.Format("02 Jan 2006"),
			})
			if err != nil {
				fmt.Printf("No-show cancellation email failed for %s: %v\n", r.email, err)
			}
		}()
		fmt.Printf("No-show cancellation: booking %s\n", r.ref)
		h.raiseNoShowRefund(ctx, r.ref)
	}
}
