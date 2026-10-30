package latearrival

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/kumbh/capsule-booking/internal/notify"
	"github.com/kumbh/capsule-booking/internal/stay"
)

// Service handles "I'm running late" updates from guests.
type Service struct {
	db *pgxpool.Pool
	// Mail is optional; when nil, staff are not emailed (the admin list still works).
	Mail func(to, subject, heading, body string) error
}

func New(db *pgxpool.Pool) *Service { return &Service{db: db} }

type createReq struct {
	Reason          string   `json:"reason"`
	ExpectedArrival string   `json:"expected_arrival"`
	Latitude        *float64 `json:"latitude"`
	Longitude       *float64 `json:"longitude"`
}

func fail(c *gin.Context, code int, msg string) {
	c.JSON(code, gin.H{"success": false, "error": msg})
}

func mapURL(lat, lng *float64) string {
	if lat == nil || lng == nil {
		return ""
	}
	return fmt.Sprintf("https://www.google.com/maps?q=%.6f,%.6f", *lat, *lng)
}

func orDash(s string) string {
	if strings.TrimSpace(s) == "" {
		return "-"
	}
	return s
}

// Create: POST /api/v1/bookings/:id/late-notice (guest)
func (s *Service) Create(c *gin.Context) {
	userID := c.GetString("user_id")
	id := c.Param("id")

	var req createReq
	if err := c.ShouldBindJSON(&req); err != nil {
		fail(c, http.StatusBadRequest, "Please tell us why you are running late.")
		return
	}
	reason := strings.TrimSpace(req.Reason)
	if reason == "" || utf8.RuneCountInString(reason) > 500 {
		fail(c, http.StatusBadRequest, "Please give a reason (up to 500 characters).")
		return
	}
	expected := strings.TrimSpace(req.ExpectedArrival)
	if utf8.RuneCountInString(expected) > 40 {
		expected = string([]rune(expected)[:40])
	}
	if (req.Latitude == nil) != (req.Longitude == nil) {
		fail(c, http.StatusBadRequest, "Location is incomplete.")
		return
	}
	if req.Latitude != nil {
		if *req.Latitude < -90 || *req.Latitude > 90 || *req.Longitude < -180 || *req.Longitude > 180 {
			fail(c, http.StatusBadRequest, "Location is not valid.")
			return
		}
	}

	ctx := c.Request.Context()
	var status, ref, guest, phone, tent string
	var checkIn, checkOut time.Time
	var checkedInAt *time.Time
	err := s.db.QueryRow(ctx, `
SELECT b.status, b.booking_ref, b.check_in_date, b.check_out_date, b.checked_in_at,
       u.name, COALESCE(u.phone, ''), t.tent_number
FROM bookings b
JOIN users u ON u.id = b.user_id
JOIN tents t ON t.id = b.tent_id
WHERE b.id = $1 AND b.user_id = $2`, id, userID,
	).Scan(&status, &ref, &checkIn, &checkOut, &checkedInAt, &guest, &phone, &tent)
	if err != nil {
		fail(c, http.StatusNotFound, "Booking not found")
		return
	}
	if status != "confirmed" {
		fail(c, http.StatusBadRequest, "This booking is "+status+".")
		return
	}
	if checkedInAt != nil {
		fail(c, http.StatusBadRequest, "You are already checked in.")
		return
	}
	today := time.Now().In(stay.IST).Format("2006-01-02")
	if today < checkIn.Format("2006-01-02") || today >= checkOut.Format("2006-01-02") {
		fail(c, http.StatusBadRequest, "You can send this update on your check-in day, or during your stay before you check in.")
		return
	}

	var recent int
	_ = s.db.QueryRow(ctx, `SELECT COUNT(*) FROM late_arrivals
WHERE booking_id = $1 AND created_at > NOW() - INTERVAL '2 minutes'`, id).Scan(&recent)
	if recent > 0 {
		fail(c, http.StatusTooManyRequests, "We have just received your update. Please wait a moment before sending another.")
		return
	}

	if _, err := s.db.Exec(ctx, `
INSERT INTO late_arrivals (booking_id, user_id, reason, expected_arrival, latitude, longitude)
VALUES ($1, $2, $3, NULLIF($4, ''), $5, $6)`,
		id, userID, reason, expected, req.Latitude, req.Longitude); err != nil {
		log.Printf("late arrival insert failed: %v", err)
		fail(c, http.StatusInternalServerError, "Could not save your update, please try again.")
		return
	}

	notify.SendToUser(s.db, userID, "We received your update",
		"Thanks for letting us know you are running late. Our team will contact you shortly.", "booking")
	go s.alertStaff(ref, guest, phone, tent, reason, expected, req.Latitude, req.Longitude)

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "Thank you for letting us know. Our team has been alerted and will contact you shortly.",
	})
}

func (s *Service) alertStaff(ref, guest, phone, tent, reason, expected string, lat, lng *float64) {
	if s.Mail == nil {
		return
	}
	var to string
	_ = s.db.QueryRow(context.Background(),
		`SELECT COALESCE(value, '') FROM app_settings WHERE key = 'support_email'`).Scan(&to)
	to = strings.TrimSpace(to)
	if to == "" {
		return
	}
	parts := []string{
		fmt.Sprintf("Guest %s (phone %s), booking %s, tent %s, says they are running late.", guest, orDash(phone), ref, tent),
		"Reason: " + reason + ".",
	}
	if expected != "" {
		parts = append(parts, "Expected arrival: "+expected+".")
	}
	if u := mapURL(lat, lng); u != "" {
		parts = append(parts, "Location: "+u)
	} else {
		parts = append(parts, "No location shared.")
	}
	parts = append(parts, "Please contact the guest.")
	if err := s.Mail(to, "Late arrival - booking "+ref, "A guest is running late", strings.Join(parts, " ")); err != nil {
		log.Printf("late arrival: email to staff failed: %v", err)
	}
}

// AdminList: GET /api/v1/admin/late-arrivals?status=new|acknowledged|all
func (s *Service) AdminList(c *gin.Context) {
	status := c.DefaultQuery("status", "new")
	where := ""
	args := []interface{}{}
	if status == "new" || status == "acknowledged" {
		where = "WHERE l.status = $1"
		args = append(args, status)
	}
	rows, err := s.db.Query(c.Request.Context(), `
SELECT l.id::text, b.booking_ref, u.name, COALESCE(u.phone, ''), t.tent_number,
       l.reason, COALESCE(l.expected_arrival, ''), l.latitude, l.longitude,
       l.status, l.created_at, l.acknowledged_at
FROM late_arrivals l
JOIN bookings b ON b.id = l.booking_id
JOIN users u ON u.id = l.user_id
JOIN tents t ON t.id = b.tent_id `+where+`
ORDER BY l.created_at DESC LIMIT 200`, args...)
	if err != nil {
		fail(c, http.StatusInternalServerError, "Failed to load late arrivals")
		return
	}
	defer rows.Close()

	out := []gin.H{}
	for rows.Next() {
		var id, ref, name, phone, tent, reason, expected, st string
		var lat, lng *float64
		var created time.Time
		var acked *time.Time
		if err := rows.Scan(&id, &ref, &name, &phone, &tent, &reason, &expected, &lat, &lng, &st, &created, &acked); err != nil {
			continue
		}
		out = append(out, gin.H{
			"id": id, "booking_ref": ref, "guest_name": name, "guest_phone": phone,
			"tent_number": tent, "reason": reason, "expected_arrival": expected,
			"latitude": lat, "longitude": lng, "map_url": mapURL(lat, lng),
			"status": st, "created_at": created, "acknowledged_at": acked,
		})
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": out})
}

// AdminAck: POST /api/v1/admin/late-arrivals/:id/ack
func (s *Service) AdminAck(c *gin.Context) {
	tag, err := s.db.Exec(c.Request.Context(), `
UPDATE late_arrivals SET status = 'acknowledged', acknowledged_by = $2, acknowledged_at = NOW()
WHERE id = $1 AND status = 'new'`, c.Param("id"), c.GetString("user_id"))
	if err != nil {
		fail(c, http.StatusInternalServerError, "Failed to update")
		return
	}
	if tag.RowsAffected() == 0 {
		fail(c, http.StatusNotFound, "Not found or already handled")
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "message": "Marked as handled"})
}
