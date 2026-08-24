package booking

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/kumbh/capsule-booking/internal/mailer"
	"github.com/kumbh/capsule-booking/internal/notify"
	"github.com/kumbh/capsule-booking/internal/refund"
)

type Handler struct {
	db      *pgxpool.Pool
	mailer  *mailer.Mailer
	refunds *refund.Service
}

func NewHandler(db *pgxpool.Pool, m *mailer.Mailer, r *refund.Service) *Handler {
	return &Handler{db: db, mailer: m, refunds: r}
}

type Tent struct {
	ID          string   `json:"id"`
	TentNumber  string   `json:"tent_number"`
	Type        string   `json:"type"`
	Description string   `json:"description"`
	Capacity    int      `json:"capacity"`
	PricePerDay float64  `json:"price_per_day"`
	Location    string   `json:"location"`
	Amenities   []string `json:"amenities"`
	ImageURLs   []string `json:"image_urls"`
	IsActive    bool     `json:"is_active"`
}

type Booking struct {
	ID             uuid.UUID `json:"id"`
	BookingRef     string    `json:"booking_ref"`
	UserID         uuid.UUID `json:"user_id"`
	TentID         uuid.UUID `json:"tent_id"`
	CheckInDate    time.Time `json:"check_in_date"`
	CheckOutDate   time.Time `json:"check_out_date"`
	Nights         int       `json:"nights"`
	Guests         int       `json:"guests"`
	TotalAmount    float64   `json:"total_amount"`
	Status         string    `json:"status"`
	SpecialRequest string    `json:"special_request"`
	QRToken        string    `json:"qr_token,omitempty"`
	CreatedAt      time.Time `json:"created_at"`
}

type CreateBookingRequest struct {
	TentID         string `json:"tent_id"          binding:"required"`
	CheckIn        string `json:"check_in"         binding:"required"`
	CheckOut       string `json:"check_out"        binding:"required"`
	Guests         int    `json:"guests"           binding:"required,min=1"`
	SpecialRequest string `json:"special_request"`
}

type AvailabilityQuery struct {
	TentID   string `form:"tent_id"`
	CheckIn  string `form:"check_in"`
	CheckOut string `form:"check_out"`
}

func scanTextArray(arr pgtype.Array[pgtype.Text]) []string {
	var out []string
	for _, e := range arr.Elements {
		if e.Valid {
			out = append(out, e.String)
		}
	}
	if out == nil {
		return []string{}
	}
	return out
}

// generateQRToken creates a unique token for QR check-in
func generateQRToken(bookingID string) string {
	h := sha256.New()
	h.Write([]byte(bookingID + time.Now().String()))
	return fmt.Sprintf("%x", h.Sum(nil))
}

func (h *Handler) ListTents(c *gin.Context) {
	tentType := c.Query("type")
	ctx := context.Background()
	query := `SELECT id, tent_number, type, description, capacity, price_per_day,
               location, amenities, image_urls, is_active
               FROM tents WHERE is_active = true`
	args := []interface{}{}
	if tentType != "" {
		query += ` AND type = $1`
		args = append(args, tentType)
	}
	query += ` ORDER BY price_per_day ASC`
	rows, err := h.db.Query(ctx, query, args...)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "error": "Failed to fetch tents"})
		return
	}
	defer rows.Close()
	var tents []Tent
	for rows.Next() {
		var t Tent
		var amenities, imageURLs pgtype.Array[pgtype.Text]
		if err := rows.Scan(&t.ID, &t.TentNumber, &t.Type, &t.Description,
			&t.Capacity, &t.PricePerDay, &t.Location,
			&amenities, &imageURLs, &t.IsActive); err != nil {
			continue
		}
		t.Amenities = scanTextArray(amenities)
		t.ImageURLs = scanTextArray(imageURLs)
		tents = append(tents, t)
	}
	if tents == nil {
		tents = []Tent{}
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": tents})
}

func (h *Handler) GetTent(c *gin.Context) {
	id := c.Param("id")
	var t Tent
	var amenities, imageURLs pgtype.Array[pgtype.Text]
	err := h.db.QueryRow(context.Background(), `
        SELECT id, tent_number, type, description, capacity, price_per_day,
               location, amenities, image_urls, is_active
        FROM tents WHERE id = $1 AND is_active = true
    `, id).Scan(&t.ID, &t.TentNumber, &t.Type, &t.Description,
		&t.Capacity, &t.PricePerDay, &t.Location,
		&amenities, &imageURLs, &t.IsActive)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"success": false, "error": "Tent not found"})
		return
	}
	t.Amenities = scanTextArray(amenities)
	t.ImageURLs = scanTextArray(imageURLs)
	c.JSON(http.StatusOK, gin.H{"success": true, "data": t})
}

func (h *Handler) CheckAvailability(c *gin.Context) {
	var q AvailabilityQuery
	if err := c.ShouldBindQuery(&q); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": "Provide tent_id, check_in, check_out"})
		return
	}
	checkIn, err1 := time.Parse("2006-01-02", q.CheckIn)
	checkOut, err2 := time.Parse("2006-01-02", q.CheckOut)
	if err1 != nil || err2 != nil || !checkOut.After(checkIn) {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": "Invalid dates"})
		return
	}
	var booked int
	h.db.QueryRow(context.Background(), `
        SELECT COUNT(*) FROM bookings
        WHERE tent_id = $1 AND status != 'cancelled'
          AND check_in_date < $3 AND check_out_date > $2
    `, q.TentID, checkIn, checkOut).Scan(&booked)
	nights := int(checkOut.Sub(checkIn).Hours() / 24)
	c.JSON(http.StatusOK, gin.H{"success": true, "data": gin.H{
		"available": booked == 0,
		"nights":    nights,
	}})
}

func (h *Handler) CreateBooking(c *gin.Context) {
	userID := c.GetString("user_id")
	var req CreateBookingRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": err.Error()})
		return
	}
	checkIn, err1 := time.Parse("2006-01-02", req.CheckIn)
	checkOut, err2 := time.Parse("2006-01-02", req.CheckOut)
	if err1 != nil || err2 != nil || !checkOut.After(checkIn) {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": "Invalid dates"})
		return
	}

	// Fetch user email + name for confirmation email
	var guestName, guestEmail string
	h.db.QueryRow(context.Background(),
		`SELECT name, email FROM users WHERE id = $1`, userID,
	).Scan(&guestName, &guestEmail)

	var tent Tent
	err := h.db.QueryRow(context.Background(), `
        SELECT id, tent_number, type, price_per_day, is_active FROM tents WHERE id = $1
    `, req.TentID).Scan(&tent.ID, &tent.TentNumber, &tent.Type, &tent.PricePerDay, &tent.IsActive)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"success": false, "error": "Tent not found"})
		return
	}
	if !tent.IsActive {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": "Tent not available"})
		return
	}

	var booked int
	h.db.QueryRow(context.Background(), `
        SELECT COUNT(*) FROM bookings
        WHERE tent_id = $1 AND status != 'cancelled'
          AND check_in_date < $3 AND check_out_date > $2
    `, req.TentID, checkIn, checkOut).Scan(&booked)
	if booked > 0 {
		c.JSON(http.StatusConflict, gin.H{"success": false, "error": "Tent not available for selected dates"})
		return
	}

	nights := int(checkOut.Sub(checkIn).Hours() / 24)
	totalAmount := float64(nights) * tent.PricePerDay
	bookingRef := fmt.Sprintf("KMB-%d-%05d", time.Now().Year(), time.Now().UnixNano()%100000)

	// Generate QR token
	newID := uuid.New()
	qrToken := generateQRToken(newID.String())

	var b Booking
	err = h.db.QueryRow(context.Background(), `
        INSERT INTO bookings (id, booking_ref, user_id, tent_id, check_in_date, check_out_date,
            nights, guests, total_amount, status, special_request, qr_token, created_at, updated_at)
        VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,'pending',$10,$11,NOW(),NOW())
        RETURNING id, booking_ref, user_id, tent_id, check_in_date, check_out_date,
            nights, guests, total_amount, status, special_request, qr_token, created_at
    `, newID, bookingRef, userID, tent.ID, checkIn, checkOut,
		nights, req.Guests, totalAmount, req.SpecialRequest, qrToken,
	).Scan(&b.ID, &b.BookingRef, &b.UserID, &b.TentID, &b.CheckInDate, &b.CheckOutDate,
		&b.Nights, &b.Guests, &b.TotalAmount, &b.Status, &b.SpecialRequest, &b.QRToken, &b.CreatedAt)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "error": "Failed to create booking: " + err.Error()})
		return
	}

	// Save in-app notification
	notify.SendToUser(h.db, userID,
		"Booking Created",
		fmt.Sprintf("Your booking %s is created. Complete payment to confirm.", b.BookingRef),
		"booking",
	)

	// Send booking confirmation email
	go func() {
		if guestEmail == "" {
			return
		}
		emailData := mailer.BookingEmailData{
			GuestName:   guestName,
			BookingRef:  b.BookingRef,
			TentName:    tent.TentNumber,
			TentType:    tent.Type,
			CheckIn:     b.CheckInDate.Format("02 Jan 2006"),
			CheckOut:    b.CheckOutDate.Format("02 Jan 2006"),
			Nights:      b.Nights,
			TotalAmount: b.TotalAmount,
			BookingDate: b.CreatedAt.Format("02 Jan 2006"),
		}
		if err := h.mailer.SendBookingConfirmation(guestEmail, emailData); err != nil {
			fmt.Printf("Booking email failed for %s: %v\n", guestEmail, err)
		} else {
			fmt.Printf("Booking confirmation sent to %s\n", guestEmail)
		}
	}()

	c.JSON(http.StatusCreated, gin.H{"success": true, "message": "Booking created. Complete payment to confirm.", "data": b})
}

func (h *Handler) MyBookings(c *gin.Context) {
	userID := c.GetString("user_id")
	rows, err := h.db.Query(context.Background(), `
        SELECT id, booking_ref, user_id, tent_id, check_in_date, check_out_date,
               nights, guests, total_amount, status, special_request,
               COALESCE(qr_token,''), created_at
        FROM bookings WHERE user_id = $1 ORDER BY created_at DESC
    `, userID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "error": "Failed to fetch bookings"})
		return
	}
	defer rows.Close()
	var bookings []Booking
	for rows.Next() {
		var b Booking
		if err := rows.Scan(&b.ID, &b.BookingRef, &b.UserID, &b.TentID,
			&b.CheckInDate, &b.CheckOutDate, &b.Nights, &b.Guests,
			&b.TotalAmount, &b.Status, &b.SpecialRequest, &b.QRToken, &b.CreatedAt); err != nil {
			continue
		}
		bookings = append(bookings, b)
	}
	if bookings == nil {
		bookings = []Booking{}
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": bookings})
}

func (h *Handler) GetBooking(c *gin.Context) {
	userID := c.GetString("user_id")
	id := c.Param("id")
	var b Booking
	err := h.db.QueryRow(context.Background(), `
        SELECT id, booking_ref, user_id, tent_id, check_in_date, check_out_date,
               nights, guests, total_amount, status, special_request,
               COALESCE(qr_token,''), created_at
        FROM bookings WHERE id = $1 AND user_id = $2
    `, id, userID).Scan(&b.ID, &b.BookingRef, &b.UserID, &b.TentID,
		&b.CheckInDate, &b.CheckOutDate, &b.Nights, &b.Guests,
		&b.TotalAmount, &b.Status, &b.SpecialRequest, &b.QRToken, &b.CreatedAt)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"success": false, "error": "Booking not found"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": b})
}

// GetQRCode returns the QR token for a confirmed booking (used for check-in)
func (h *Handler) GetQRCode(c *gin.Context) {
	userID := c.GetString("user_id")
	id := c.Param("id")

	var bookingRef, status, qrToken string
	err := h.db.QueryRow(context.Background(), `
		SELECT booking_ref, status, COALESCE(qr_token,'')
		FROM bookings WHERE id = $1 AND user_id = $2
	`, id, userID).Scan(&bookingRef, &status, &qrToken)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"success": false, "error": "Booking not found"})
		return
	}
	if status != "confirmed" {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": "QR code only available for confirmed bookings"})
		return
	}

	// QR content: encode booking ref + token for scanning
	appURL := "http://localhost:8082"
	qrContent := fmt.Sprintf("%s/api/v1/admin/checkin?token=%s", appURL, qrToken)

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data": gin.H{
			"booking_ref": bookingRef,
			"qr_token":    qrToken,
			"qr_content":  qrContent,
			"status":      status,
		},
	})
}

type CancelBookingRequest struct {
	Reason string `json:"reason"`
}

// CancelBooking cancels a booking and, when it was paid online, automatically
// initiates a refund to the original payment method under the cancellation
// policy. The booking row and the pending refund row are written in one
// transaction; the gateway call happens after the commit so a slow Razorpay
// response can never hold a database lock open.
func (h *Handler) CancelBooking(c *gin.Context) {
	userID := c.GetString("user_id")
	id := c.Param("id")
	ctx := c.Request.Context()

	var req CancelBookingRequest
	_ = c.ShouldBindJSON(&req) // body is optional

	tx, err := h.db.Begin(ctx)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "error": "Failed to start cancellation"})
		return
	}
	defer tx.Rollback(ctx)

	// Lock the booking so two taps on Cancel cannot both reach the refund step.
	var status string
	var checkIn time.Time
	err = tx.QueryRow(ctx, `
        SELECT status, check_in_date FROM bookings
        WHERE id = $1 AND user_id = $2
        FOR UPDATE
    `, id, userID).Scan(&status, &checkIn)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"success": false, "error": "Booking not found"})
		return
	}
	if status == "cancelled" {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": "Already cancelled"})
		return
	}
	if status == "completed" {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": "Cannot cancel completed booking"})
		return
	}

	// Details for the emails, read inside the same transaction.
	var guestName, guestEmail, tentNumber, bookingRef string
	var checkOut time.Time
	tx.QueryRow(ctx, `
        SELECT u.name, u.email, t.tent_number, bk.booking_ref, bk.check_out_date
        FROM bookings bk
        JOIN users u ON u.id = bk.user_id
        JOIN tents t ON t.id = bk.tent_id
        WHERE bk.id = $1
    `, id).Scan(&guestName, &guestEmail, &tentNumber, &bookingRef, &checkOut)

	// ── Work out the refund, if this booking was paid online ──────────────
	pay, err := h.refunds.FindPaidPayment(ctx, tx, id)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "error": "Failed to look up payment"})
		return
	}

	paidAmount := 0.0
	if pay != nil {
		paidAmount = pay.Amount - pay.RefundedAmount
		if paidAmount < 0 {
			paidAmount = 0
		}
	}
	quote := refund.Evaluate(paidAmount, checkIn, time.Now())

	var refundID string
	if pay != nil && quote.Eligible {
		refundID, err = h.refunds.CreatePending(ctx, tx, userID, id, pay, quote, req.Reason)
		if err != nil {
			if errors.Is(err, refund.ErrAlreadyRefunded) {
				c.JSON(http.StatusConflict, gin.H{"success": false, "error": "A refund is already being processed for this booking"})
				return
			}
			c.JSON(http.StatusInternalServerError, gin.H{"success": false, "error": "Failed to record refund"})
			return
		}
	}

	if _, err := tx.Exec(ctx, `
        UPDATE bookings
        SET status='cancelled', cancelled_at=NOW(), cancellation_reason=$2, updated_at=NOW()
        WHERE id=$1
    `, id, nullIfEmpty(req.Reason)); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "error": "Failed to cancel booking"})
		return
	}

	if err := tx.Commit(ctx); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "error": "Failed to cancel booking"})
		return
	}

	// ── Booking is cancelled from here on; refund happens against the gateway ──
	resp := gin.H{
		"booking_id":       id,
		"booking_ref":      bookingRef,
		"status":           "cancelled",
		"refunded":         false,
		"refund_amount":    0.0,
		"amount_paid":      quote.AmountPaid,
		"cancellation_fee": quote.CancellationFee,
		"paid_online":      pay != nil,
		"policy_label":     quote.PolicyLabel,
		"message":          quote.Message,
	}

	if refundID != "" {
		rec := h.refunds.Submit(ctx, refundID)

		resp["refunded"] = rec.Status != "failed"
		resp["refund_amount"] = rec.Amount
		resp["refund_id"] = rec.ID
		resp["refund_status"] = rec.Status
		resp["razorpay_refund_id"] = rec.RazorpayRefundID
		resp["expected_days_min"] = rec.ExpectedDaysMin
		resp["expected_days_max"] = rec.ExpectedDaysMax
		resp["expected_completion_date"] = rec.ExpectedCompletionDate
		resp["message"] = rec.Message
		resp["refund"] = rec

		if rec.Status != "failed" {
			go h.refunds.NotifyInitiated(context.Background(), userID, rec)
		} else {
			notify.SendToUser(h.db, userID,
				"Refund Needs Attention",
				fmt.Sprintf("We could not auto-process the refund for booking %s. Our team will complete it manually.", bookingRef),
				"refund",
			)
		}
	}

	// Save in-app notification
	notify.SendToUser(h.db, userID,
		"Booking Cancelled",
		fmt.Sprintf("Your booking %s has been cancelled.", bookingRef),
		"booking",
	)

	// Send cancellation email
	go func() {
		if guestEmail == "" {
			return
		}
		emailData := mailer.CancellationEmailData{
			GuestName:  guestName,
			BookingRef: bookingRef,
			TentName:   tentNumber,
			CheckIn:    checkIn.Format("02 Jan 2006"),
			CheckOut:   checkOut.Format("02 Jan 2006"),
		}
		if err := h.mailer.SendCancellation(guestEmail, emailData); err != nil {
			fmt.Printf("Cancellation email failed for %s: %v\n", guestEmail, err)
		} else {
			fmt.Printf("Cancellation email sent to %s\n", guestEmail)
		}
	}()

	message := "Booking cancelled"
	if resp["refunded"] == true {
		message = "Booking cancelled and refund initiated"
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "message": message, "data": resp})
}

func nullIfEmpty(s string) interface{} {
	if s == "" {
		return nil
	}
	return s
}
