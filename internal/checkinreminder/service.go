package checkinreminder

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/kumbh/capsule-booking/internal/notify"
	"github.com/kumbh/capsule-booking/internal/stay"
	"github.com/kumbh/capsule-booking/internal/whatsapp"
)

const (
	leadTime   = 15 * time.Minute // "before" message goes out this long before check-in
	lateAfter  = 15 * time.Minute // "late" message goes out this long after check-in
	lateWindow = 45 * time.Minute // ...and is dropped if it would arrive after this much more (noon)
)

type kind int

const (
	kindBefore kind = iota
	kindLate
)

// Service sends the two check-in reminders. Mail is optional: when nil, only
// push and WhatsApp go out.
type Service struct {
	db   *pgxpool.Pool
	wa   *whatsapp.Client
	Mail func(to, subject, heading, body string) error
}

func New(db *pgxpool.Pool, wa *whatsapp.Client) *Service {
	return &Service{db: db, wa: wa}
}

// Start runs the sweeper until ctx is cancelled.
func (s *Service) Start(ctx context.Context) {
	ticker := time.NewTicker(30 * time.Second)
	go func() {
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case t := <-ticker.C:
				s.tick(ctx, t)
			}
		}
	}()
}

func (s *Service) tick(ctx context.Context, now time.Time) {
	ist := now.In(stay.IST)
	checkIn := stay.CheckInAt(ist) // 11:00 IST today
	beforeStart := checkIn.Add(-leadTime)
	lateStart := checkIn.Add(lateAfter)

	switch {
	case !ist.Before(beforeStart) && ist.Before(checkIn):
		s.run(ctx, kindBefore, ist, false)
	case !ist.Before(lateStart) && ist.Before(lateStart.Add(lateWindow)):
		s.run(ctx, kindLate, ist, false)
	}
}

type target struct{ userID, ref, name, email, phone, tent string }

// run claims every due booking atomically (the UPDATE both selects and marks
// it), then delivers. force ignores the "booked before the reminder time" rule.
func (s *Service) run(ctx context.Context, k kind, ist time.Time, force bool) (int, error) {
	checkIn := stay.CheckInAt(ist)
	flag, cutoff := "checkin_reminder_sent_at", checkIn.Add(-leadTime)
	if k == kindLate {
		flag, cutoff = "checkin_late_sent_at", checkIn
	}

	q := fmt.Sprintf(`
WITH c AS (
UPDATE bookings SET %s = NOW()
WHERE status = 'confirmed'
  AND checked_in_at IS NULL
  AND %s IS NULL
  AND check_in_date = $1::text::date
  AND ($2::boolean OR created_at <= $3::timestamptz)
RETURNING id, user_id, booking_ref, tent_id
)
SELECT c.user_id::text, c.booking_ref, u.name, u.email, COALESCE(u.phone,''), t.tent_number
FROM c
JOIN users u ON u.id = c.user_id
JOIN tents t ON t.id = c.tent_id`, flag, flag)

	rows, err := s.db.Query(ctx, q, ist.Format("2006-01-02"), force, cutoff)
	if err != nil {
		fmt.Printf("checkin reminder: claim failed: %v\n", err)
		return 0, err
	}
	var targets []target
	for rows.Next() {
		var t target
		if err := rows.Scan(&t.userID, &t.ref, &t.name, &t.email, &t.phone, &t.tent); err != nil {
			rows.Close()
			return 0, err
		}
		targets = append(targets, t)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}

	for _, t := range targets {
		go s.deliver(k, t)
	}
	if len(targets) > 0 {
		fmt.Printf("checkin reminder (%s): sending to %d guest(s)\n", map[kind]string{kindBefore: "before", kindLate: "late"}[k], len(targets))
	}
	return len(targets), nil
}

func texts(k kind, t target) (title, heading, body string) {
	contact := ""
	if c := os.Getenv("SUPPORT_CONTACT"); c != "" {
		contact = " You can reach us at " + c + "."
	}
	if k == kindBefore {
		return "Check-in at " + stay.CheckInLabel,
			"Your check-in is at " + stay.CheckInLabel,
			fmt.Sprintf("Hi %s, your check-in time for booking %s is %s today. We look forward to welcoming you!", t.name, t.ref, stay.CheckInLabel)
	}
	return "Running late?",
		"We haven't seen you yet",
		fmt.Sprintf("Hi %s, your check-in time for booking %s was %s and we haven't seen you yet. If you are running late, please contact us.%s", t.name, t.ref, stay.CheckInLabel, contact)
}

func (s *Service) deliver(k kind, t target) {
	title, heading, body := texts(k, t)

	// 1) in-app notification + push
	notify.SendToUser(s.db, t.userID, title, body, "checkin_help")

	// 2) email (only when the mailer hook is wired)
	if s.Mail != nil && t.email != "" {
		if err := s.Mail(t.email, title+" - booking "+t.ref, heading, body); err != nil {
			fmt.Printf("checkin reminder: email to %s failed: %v\n", t.email, err)
		}
	}

	// 3) WhatsApp
	if s.wa != nil {
		to, ok := whatsapp.NormalizeIndianNumber(t.phone)
		if !ok {
			return
		}
		envName := "WHATSAPP_TEMPLATE_CHECKIN_BEFORE"
		if k == kindLate {
			envName = "WHATSAPP_TEMPLATE_CHECKIN_LATE"
		}
		var err error
		if tmpl := os.Getenv(envName); tmpl != "" {
			lang := os.Getenv("WHATSAPP_TEMPLATE_LANG")
			if lang == "" {
				lang = "en"
			}
			err = s.wa.SendTemplate(to, tmpl, lang, []string{t.name, t.ref})
		} else {
			err = s.wa.SendText(to, body) // only delivers inside the 24h window
		}
		if err != nil {
			fmt.Printf("checkin reminder: whatsapp to %s failed: %v\n", to, err)
		}
	}
}

// RunNowHandler forces a run for TODAY's bookings regardless of the clock.
// Disabled in production so it can never mass-message real guests.
//
//	POST /api/v1/admin/checkin-reminders/run?kind=before|late
func (s *Service) RunNowHandler(c *gin.Context) {
	if os.Getenv("APP_ENV") == "production" {
		c.JSON(http.StatusNotFound, gin.H{"error": "not found"})
		return
	}
	k := kindBefore
	switch c.Query("kind") {
	case "before":
	case "late":
		k = kindLate
	default:
		c.JSON(http.StatusBadRequest, gin.H{"error": "kind must be before or late"})
		return
	}
	n, err := s.run(c.Request.Context(), k, time.Now().In(stay.IST), true)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"sent": n})
}
