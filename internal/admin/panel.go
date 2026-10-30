package admin

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/kumbh/capsule-booking/internal/database"
	"github.com/kumbh/capsule-booking/internal/models"
	"github.com/kumbh/capsule-booking/internal/notify"
	"github.com/kumbh/capsule-booking/internal/refund"
	"github.com/kumbh/capsule-booking/internal/stay"
)

// additionalGuest mirrors booking.AdditionalGuest — duplicated rather than
// imported, same pattern as the rest of this codebase's per-package DTOs.
type additionalGuest struct {
	Name  string `json:"name"`
	Phone string `json:"phone"`
}

// ─── Booking detail ───────────────────────────────────────────────────────────

// GetBookingDetail returns one booking with its guest, tent, payment and
// refund all resolved. GET /admin/bookings/:id
func GetBookingDetail(c *gin.Context) {
	ctx := context.Background()
	id := c.Param("id")

	var (
		bookingRef, status, specialRequest, adminNotes, qrToken  string
		userID, tentID                                           string
		guestName, guestEmail, guestPhone                        string
		nationality, country, passportStatus                     string
		passportURL                                              *string
		tentNumber, tentType, tentLocation                       string
		checkIn, checkOut, createdAt                             time.Time
		cancelledAt, checkedInAt, checkedOutAt                   *time.Time
		nights, guests                                           int
		baseAmount, cgstAmount, sgstAmount, gstRate, totalAmount float64
		additionalGuestsRaw                                      []byte
	)

	err := database.Pool.QueryRow(ctx, `
		SELECT b.booking_ref, b.status, COALESCE(b.special_request,''), COALESCE(b.admin_notes,''),
		       COALESCE(b.qr_token,''), b.user_id, b.tent_id,
		       b.check_in_date, b.check_out_date, b.created_at,
		       b.cancelled_at, b.checked_in_at, b.checked_out_at,
		       b.nights, b.guests, b.base_amount, b.cgst_amount, b.sgst_amount, b.gst_rate,
		       b.total_amount, b.additional_guests,
		       u.name, u.email, u.phone, u.nationality, u.country,
		       COALESCE(u.passport_status,'none'), u.passport_url,
		       t.tent_number, t.type, t.location
		FROM bookings b
		JOIN users u ON u.id = b.user_id
		JOIN tents t ON t.id = b.tent_id
		WHERE b.id = $1
	`, id).Scan(&bookingRef, &status, &specialRequest, &adminNotes, &qrToken, &userID, &tentID,
		&checkIn, &checkOut, &createdAt, &cancelledAt, &checkedInAt, &checkedOutAt,
		&nights, &guests, &baseAmount, &cgstAmount, &sgstAmount, &gstRate, &totalAmount, &additionalGuestsRaw,
		&guestName, &guestEmail, &guestPhone, &nationality, &country,
		&passportStatus, &passportURL,
		&tentNumber, &tentType, &tentLocation)
	if err != nil {
		c.JSON(http.StatusNotFound, models.APIResponse{Error: "booking not found"})
		return
	}

	// Payment (latest attempt)
	payment := gin.H{}
	var payStatus, payRzpID, payOrderID string
	var payAmount, payRefunded float64
	var payAt time.Time
	if err := database.Pool.QueryRow(ctx, `
		SELECT status, COALESCE(razorpay_payment_id,''), COALESCE(razorpay_order_id,''),
		       amount, COALESCE(refunded_amount,0), created_at
		FROM payments WHERE booking_id = $1 ORDER BY created_at DESC LIMIT 1
	`, id).Scan(&payStatus, &payRzpID, &payOrderID, &payAmount, &payRefunded, &payAt); err == nil {
		payment = gin.H{
			"status": payStatus, "razorpay_payment_id": payRzpID,
			"razorpay_order_id": payOrderID, "amount": payAmount,
			"refunded_amount": payRefunded, "created_at": payAt,
		}
	}

	// Refund, if one was raised
	var refundData interface{}
	if Refunds != nil {
		if rec, err := Refunds.GetByBookingID(ctx, id, ""); err == nil {
			refundData = rec
		}
	}

	var additionalGuests []additionalGuest
	_ = json.Unmarshal(additionalGuestsRaw, &additionalGuests)

	// Accounting Details breakdown (Phase 1 of the finance module) — Paid is
	// whatever was ever successfully charged (a later refund is reported
	// separately, not netted out here); Outstanding is only nonzero while
	// the booking has never been paid at all. Gateway Charges is a Phase 4
	// placeholder — no gateway-settlement fee is captured yet.
	paidAmount := 0.0
	if payStatus == "success" || payStatus == "refunded" || payStatus == "partially_refunded" {
		paidAmount = payAmount
	}
	outstanding := 0.0
	if status == "pending" {
		outstanding = totalAmount - paidAmount
	}
	refundedAmount := 0.0
	if rec, ok := refundData.(refund.Record); ok && rec.Status == "processed" {
		refundedAmount = rec.Amount
	}

	c.JSON(http.StatusOK, models.APIResponse{Success: true, Data: gin.H{
		"id": id, "booking_ref": bookingRef, "status": status,
		"check_in": checkIn, "check_out": checkOut, "nights": nights,
		"guests": guests, "total_amount": totalAmount,
		"special_request": specialRequest, "admin_notes": adminNotes,
		"qr_token": qrToken, "created_at": createdAt,
		"cancelled_at": cancelledAt, "checked_in_at": checkedInAt, "checked_out_at": checkedOutAt,
		"guest": gin.H{
			"id": userID, "name": guestName, "email": guestEmail, "phone": guestPhone,
			"nationality": nationality, "country": country,
			"passport_status": passportStatus, "passport_url": signedPassportURLPtr(passportURL),
		},
		"tent":              gin.H{"id": tentID, "number": tentNumber, "type": tentType, "location": tentLocation},
		"additional_guests": additionalGuests,
		"payment":           payment,
		"refund":            refundData,
		"accounting": gin.H{
			"base_amount":     baseAmount,
			"cgst_amount":     cgstAmount,
			"sgst_amount":     sgstAmount,
			"gst_rate":        gstRate,
			"booking_value":   totalAmount,
			"paid":            paidAmount,
			"outstanding":     outstanding,
			"refund":          refundedAmount,
			"gateway_charges": 0,
		},
	}})
}

// UpdateBookingNotes saves an internal note on a booking.
// PATCH /admin/bookings/:id/notes
func UpdateBookingNotes(c *gin.Context) {
	id := c.Param("id")
	var body struct {
		Notes string `json:"notes"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, models.APIResponse{Error: err.Error()})
		return
	}
	res, err := database.Pool.Exec(context.Background(),
		`UPDATE bookings SET admin_notes=$1, updated_at=NOW() WHERE id=$2`, body.Notes, id)
	if err != nil || res.RowsAffected() == 0 {
		c.JSON(http.StatusNotFound, models.APIResponse{Error: "booking not found"})
		return
	}
	c.JSON(http.StatusOK, models.APIResponse{Success: true, Message: "Notes saved"})
}

// ─── Check-in / check-out ─────────────────────────────────────────────────────

// LookupByToken resolves a scanned QR token to a booking so the desk can
// confirm the guest before checking them in. GET /admin/checkin?token=xxx
func LookupByToken(c *gin.Context) {
	token := strings.TrimSpace(c.Query("token"))
	if token == "" {
		c.JSON(http.StatusBadRequest, models.APIResponse{Error: "token is required"})
		return
	}

	// The QR encodes a full URL; accept either the raw token or that URL.
	if i := strings.LastIndex(token, "token="); i >= 0 {
		token = token[i+len("token="):]
	}

	var (
		id, bookingRef, status, guestName, guestEmail string
		tentNumber, tentLocation, passportStatus      string
		checkIn, checkOut                             time.Time
		checkedInAt, checkedOutAt                     *time.Time
		guests                                        int
		additionalGuestsRaw                           []byte
	)
	err := database.Pool.QueryRow(context.Background(), `
		SELECT b.id, b.booking_ref, b.status, b.check_in_date, b.check_out_date, b.guests,
		       b.checked_in_at, b.checked_out_at, b.additional_guests,
		       u.name, u.email, COALESCE(u.passport_status,'none'),
		       t.tent_number, t.location
		FROM bookings b
		JOIN users u ON u.id = b.user_id
		JOIN tents t ON t.id = b.tent_id
		WHERE b.qr_token = $1
	`, token).Scan(&id, &bookingRef, &status, &checkIn, &checkOut, &guests,
		&checkedInAt, &checkedOutAt, &additionalGuestsRaw, &guestName, &guestEmail, &passportStatus,
		&tentNumber, &tentLocation)
	if err != nil {
		c.JSON(http.StatusNotFound, models.APIResponse{Error: "No booking matches this QR code"})
		return
	}
	var additionalGuests []additionalGuest
	_ = json.Unmarshal(additionalGuestsRaw, &additionalGuests)

	now := time.Now()
	warnings := []string{}
	if status != "confirmed" {
		warnings = append(warnings, "Booking is "+status+", not confirmed")
	}
	if checkedInAt != nil {
		warnings = append(warnings, "Guest is already checked in")
	}
	if now.Before(stay.CheckInAt(checkIn)) {
		warnings = append(warnings, "Early arrival - check-in opens "+checkIn.Format("02 Jan 2006")+" at "+stay.CheckInLabel)
	}
	if now.After(stay.CheckOutAt(checkOut)) {
		warnings = append(warnings, "Check-out time ("+stay.CheckOutLabel+") has passed - guest is overstaying")
	}
	if passportStatus != "verified" {
		warnings = append(warnings, "Passport is not verified ("+passportStatus+")")
	}

	c.JSON(http.StatusOK, models.APIResponse{Success: true, Data: gin.H{
		"id": id, "booking_ref": bookingRef, "status": status,
		"check_in": checkIn, "check_out": checkOut, "check_in_time": stay.CheckInClock, "check_out_time": stay.CheckOutClock, "guests": guests,
		"checked_in_at": checkedInAt, "checked_out_at": checkedOutAt,
		"guest":             gin.H{"name": guestName, "email": guestEmail, "passport_status": passportStatus},
		"tent":              gin.H{"number": tentNumber, "location": tentLocation},
		"additional_guests": additionalGuests,
		"can_checkin":       status == "confirmed" && checkedInAt == nil,
		"warnings":          warnings,
	}})
}

// CheckIn marks a guest as arrived. POST /admin/bookings/:id/checkin
func CheckIn(c *gin.Context) {
	ctx := context.Background()
	id := c.Param("id")

	var status, userID, bookingRef string
	var checkInDate time.Time
	var checkedInAt *time.Time
	err := database.Pool.QueryRow(ctx,
		`SELECT status, user_id, booking_ref, checked_in_at, check_in_date FROM bookings WHERE id=$1`, id,
	).Scan(&status, &userID, &bookingRef, &checkedInAt, &checkInDate)
	if err != nil {
		c.JSON(http.StatusNotFound, models.APIResponse{Error: "booking not found"})
		return
	}
	if status != "confirmed" {
		c.JSON(http.StatusBadRequest, models.APIResponse{
			Error: "only confirmed bookings can be checked in (this one is " + status + ")"})
		return
	}
	if checkedInAt != nil {
		c.JSON(http.StatusBadRequest, models.APIResponse{Error: "guest is already checked in"})
		return
	}

	if _, err := database.Pool.Exec(ctx,
		`UPDATE bookings SET checked_in_at=NOW(), updated_at=NOW() WHERE id=$1`, id); err != nil {
		c.JSON(http.StatusInternalServerError, models.APIResponse{Error: "failed to check in"})
		return
	}

	notify.SendToUser(database.Pool, userID,
		"Checked In ✅",
		"Welcome! You are checked in for booking "+bookingRef+". Enjoy your stay.",
		"booking")

	msg := "Guest checked in"
	if time.Now().Before(stay.CheckInAt(checkInDate)) {
		msg = "Guest checked in EARLY (before " + stay.CheckInLabel + " check-in time)"
	}
	c.JSON(http.StatusOK, models.APIResponse{Success: true, Message: msg})
}

// CheckOut closes out a stay and marks the booking completed.
// POST /admin/bookings/:id/checkout
func CheckOut(c *gin.Context) {
	ctx := context.Background()
	id := c.Param("id")

	var userID, bookingRef string
	var checkedInAt, checkedOutAt *time.Time
	err := database.Pool.QueryRow(ctx,
		`SELECT user_id, booking_ref, checked_in_at, checked_out_at FROM bookings WHERE id=$1`, id,
	).Scan(&userID, &bookingRef, &checkedInAt, &checkedOutAt)
	if err != nil {
		c.JSON(http.StatusNotFound, models.APIResponse{Error: "booking not found"})
		return
	}
	if checkedInAt == nil {
		c.JSON(http.StatusBadRequest, models.APIResponse{Error: "guest has not checked in yet"})
		return
	}
	if checkedOutAt != nil {
		c.JSON(http.StatusBadRequest, models.APIResponse{Error: "guest is already checked out"})
		return
	}

	if _, err := database.Pool.Exec(ctx, `
		UPDATE bookings SET checked_out_at=NOW(), status='completed', updated_at=NOW(),
			original_check_out_date = COALESCE(original_check_out_date, check_out_date),
check_out_date = LEAST(check_out_date, GREATEST((NOW() AT TIME ZONE 'Asia/Kolkata')::date, check_in_date + 1)),
nights = LEAST(check_out_date, GREATEST((NOW() AT TIME ZONE 'Asia/Kolkata')::date, check_in_date + 1)) - check_in_date
		WHERE id=$1`, id); err != nil {
		c.JSON(http.StatusInternalServerError, models.APIResponse{Error: "failed to check out"})
		return
	}

	notify.SendToUser(database.Pool, userID,
		"Checked Out",
		"Thank you for staying with us. Booking "+bookingRef+" is now complete.",
		"booking")

	c.JSON(http.StatusOK, models.APIResponse{Success: true, Message: "Guest checked out"})
}

// ─── Passport verification ────────────────────────────────────────────────────

// ReviewPassport approves or rejects an uploaded passport.
// PATCH /admin/users/:id/passport  { "action": "verify" | "reject", "note": "" }
func ReviewPassport(c *gin.Context) {
	ctx := context.Background()
	id := c.Param("id")
	adminID := c.GetString("user_id")

	var body struct {
		Action string `json:"action" binding:"required"`
		Note   string `json:"note"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, models.APIResponse{Error: err.Error()})
		return
	}

	var newStatus string
	switch strings.ToLower(body.Action) {
	case "verify", "verified", "approve":
		newStatus = "verified"
	case "reject", "rejected":
		newStatus = "rejected"
	default:
		c.JSON(http.StatusBadRequest, models.APIResponse{Error: "action must be 'verify' or 'reject'"})
		return
	}

	var currentStatus string
	if err := database.Pool.QueryRow(ctx,
		`SELECT COALESCE(passport_status,'none') FROM users WHERE id=$1`, id,
	).Scan(&currentStatus); err != nil {
		c.JSON(http.StatusNotFound, models.APIResponse{Error: "guest not found"})
		return
	}
	if currentStatus == "none" {
		c.JSON(http.StatusBadRequest, models.APIResponse{Error: "this guest has not uploaded a passport yet"})
		return
	}

	// is_verified mirrors passport approval — it gates the guest's account badge.
	//
	// Every placeholder is cast explicitly. Postgres infers a parameter's type
	// from its first use, and $1 is used both as a varchar assignment and inside
	// boolean comparisons; without the casts the CASE arms come back as
	// "inconsistent types deduced for parameter $1".
	verified := newStatus == "verified"
	rejectNote := ""
	if newStatus == "rejected" {
		rejectNote = body.Note
	}

	if _, err := database.Pool.Exec(ctx, `
		UPDATE users
		SET passport_status       = $1::text,
		    passport_verified_at  = CASE WHEN $2::bool THEN NOW() ELSE NULL END,
		    passport_reviewed_by  = $3::uuid,
		    passport_reject_note  = NULLIF($4::text, ''),
		    is_verified           = $2::bool,
		    updated_at            = NOW()
		WHERE id = $5::uuid
	`, newStatus, verified, adminID, rejectNote, id); err != nil {
		fmt.Printf("passport review failed for user %s: %v\n", id, err)
		c.JSON(http.StatusInternalServerError, models.APIResponse{
			Error: "failed to update passport status: " + err.Error(),
		})
		return
	}

	if newStatus == "verified" {
		notify.SendToUser(database.Pool, id,
			"Passport Verified ✅",
			"Your passport has been verified. Your booking is ready to go.",
			"account")
	} else {
		msg := "Your passport could not be verified. Please upload a clearer copy."
		if body.Note != "" {
			msg = "Your passport could not be verified: " + body.Note
		}
		notify.SendToUser(database.Pool, id, "Passport Rejected", msg, "account")
	}

	c.JSON(http.StatusOK, models.APIResponse{
		Success: true, Message: "Passport marked " + newStatus,
		Data: gin.H{"passport_status": newStatus},
	})
}

// ─── CSV export ───────────────────────────────────────────────────────────────

// ExportBookingsCSV streams the current booking list as a spreadsheet.
// GET /admin/bookings/export?status=&search=&from=&to=
func ExportBookingsCSV(c *gin.Context) {
	ctx := context.Background()
	where, args := bookingFilters(c)

	rows, err := database.Pool.Query(ctx, `
		SELECT b.booking_ref, b.status, b.check_in_date, b.check_out_date, b.nights, b.guests,
		       b.total_amount, b.created_at, b.checked_in_at, b.checked_out_at,
		       u.name, u.email, u.phone, u.nationality, u.country,
		       t.tent_number, t.type, t.location
		FROM bookings b
		JOIN users u ON u.id = b.user_id
		JOIN tents t ON t.id = b.tent_id
		`+where+`
		ORDER BY b.created_at DESC`, args...)
	if err != nil {
		c.JSON(http.StatusInternalServerError, models.APIResponse{Error: "failed to export bookings"})
		return
	}
	defer rows.Close()

	filename := fmt.Sprintf("bookings-%s.csv", time.Now().Format("2006-01-02"))
	c.Header("Content-Type", "text/csv; charset=utf-8")
	c.Header("Content-Disposition", `attachment; filename="`+filename+`"`)

	w := csv.NewWriter(c.Writer)
	defer w.Flush()

	w.Write([]string{
		"Booking Ref", "Status", "Check In", "Check Out", "Nights", "Guests",
		"Total Amount (INR)", "Booked On", "Checked In At", "Checked Out At",
		"Guest Name", "Email", "Phone", "Nationality", "Country",
		"Tent", "Type", "Location",
	})

	for rows.Next() {
		var (
			ref, status, name, email, phone, nationality, country string
			tentNumber, tentType, location                        string
			checkIn, checkOut, createdAt                          time.Time
			checkedIn, checkedOut                                 *time.Time
			nights, guests                                        int
			amount                                                float64
		)
		if err := rows.Scan(&ref, &status, &checkIn, &checkOut, &nights, &guests,
			&amount, &createdAt, &checkedIn, &checkedOut,
			&name, &email, &phone, &nationality, &country,
			&tentNumber, &tentType, &location); err != nil {
			continue
		}
		w.Write([]string{
			ref, status,
			checkIn.Format("2006-01-02"), checkOut.Format("2006-01-02"),
			strconv.Itoa(nights), strconv.Itoa(guests),
			strconv.FormatFloat(amount, 'f', 2, 64),
			createdAt.Format("2006-01-02 15:04"),
			formatNullableTime(checkedIn), formatNullableTime(checkedOut),
			name, email, phone, nationality, country,
			tentNumber, tentType, location,
		})
	}
}

func formatNullableTime(t *time.Time) string {
	if t == nil {
		return ""
	}
	return t.Format("2006-01-02 15:04")
}

// ─── Shared booking filter builder ────────────────────────────────────────────

// bookingFilters turns the shared query params (status, search, from, to) into
// a WHERE clause and its arguments. Used by both the list and the CSV export so
// an exported file always matches what the admin is looking at.
func bookingFilters(c *gin.Context) (string, []interface{}) {
	clauses := []string{}
	args := []interface{}{}

	if status := c.Query("status"); status != "" {
		args = append(args, status)
		clauses = append(clauses, fmt.Sprintf("b.status = $%d", len(args)))
	}

	if search := strings.TrimSpace(c.Query("search")); search != "" {
		args = append(args, "%"+strings.ToLower(search)+"%")
		n := len(args)
		clauses = append(clauses, fmt.Sprintf(
			"(LOWER(b.booking_ref) LIKE $%d OR LOWER(u.name) LIKE $%d OR LOWER(u.email) LIKE $%d OR LOWER(t.tent_number) LIKE $%d)",
			n, n, n, n))
	}

	if from := c.Query("from"); from != "" {
		if d, err := time.Parse("2006-01-02", from); err == nil {
			args = append(args, d)
			clauses = append(clauses, fmt.Sprintf("b.check_in_date >= $%d", len(args)))
		}
	}
	if to := c.Query("to"); to != "" {
		if d, err := time.Parse("2006-01-02", to); err == nil {
			args = append(args, d)
			clauses = append(clauses, fmt.Sprintf("b.check_in_date <= $%d", len(args)))
		}
	}

	if len(clauses) == 0 {
		return "", args
	}
	return " WHERE " + strings.Join(clauses, " AND "), args
}

// SetNoShowHold lets staff stop the auto no-show cancellation for a booking
// (for example after the guest phoned). POST /admin/bookings/:id/hold  {"hold":true}
func SetNoShowHold(c *gin.Context) {
	var req struct {
		Hold bool `json:"hold"`
	}
	_ = c.ShouldBindJSON(&req)
	tag, err := database.Pool.Exec(context.Background(),
		`UPDATE bookings SET noshow_hold=$2, updated_at=NOW() WHERE id=$1`, c.Param("id"), req.Hold)
	if err != nil || tag.RowsAffected() == 0 {
		c.JSON(http.StatusNotFound, models.APIResponse{Error: "booking not found"})
		return
	}
	c.JSON(http.StatusOK, models.APIResponse{Success: true, Message: "hold updated"})
}
