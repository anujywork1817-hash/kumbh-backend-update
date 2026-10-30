package booking

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/kumbh/capsule-booking/internal/coupons"
	"github.com/kumbh/capsule-booking/internal/mailer"
	"github.com/kumbh/capsule-booking/internal/notify"
	"github.com/kumbh/capsule-booking/internal/refund"
	"github.com/kumbh/capsule-booking/internal/stay"
)

type Handler struct {
	db      *pgxpool.Pool
	mailer  *mailer.Mailer
	refunds *refund.Service
}

func NewHandler(db *pgxpool.Pool, m *mailer.Mailer, r *refund.Service) *Handler {
	return &Handler{db: db, mailer: m, refunds: r}
}

// pendingHoldMinutes is how long an unpaid ("pending") booking blocks its
// tent's dates for other guests. Without this, tapping "Book" and then just
// backing out — never opening Razorpay, or opening it and closing it —
// left the tent permanently reserved for nobody: every conflict check below
// treated any non-cancelled booking as occupying the dates, pending or not.
// A stale pending row now stops counting as a conflict once it's older than
// this window, and StartExpirySweeper actively cancels it so it doesn't sit
// around forever either.
const pendingHoldMinutes = 15

// notExpiredClause is the shared "does this booking actually block the
// dates" condition: never cancelled, and if it's still pending, not older
// than the payment hold window.
var notExpiredClause = fmt.Sprintf(
	`status != 'cancelled' AND (status != 'pending' OR created_at > NOW() - INTERVAL '%d minutes')`,
	pendingHoldMinutes)

// StartExpirySweeper periodically cancels pending bookings that have sat
// unpaid past pendingHoldMinutes, freeing their dates and keeping the admin
// panel's pending list from filling up with abandoned checkouts. Call once
// at startup; it runs for the life of the process.
func (h *Handler) StartExpirySweeper(ctx context.Context) {
	ticker := time.NewTicker(5 * time.Minute)
	go func() {
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				h.sendPaymentReminders(ctx)
				h.runNoShowSweep(ctx)

				// Auto-complete stays whose 11:00 AM IST check-out time has passed,
				// for guests who checked in but were never checked out at the desk.
				if ct, cerr := h.db.Exec(ctx, `
UPDATE bookings
SET status = 'completed', updated_at = NOW()
WHERE status = 'confirmed'
  AND checked_in_at IS NOT NULL
  AND checked_out_at IS NULL
  AND (check_out_date + TIME '11:00') AT TIME ZONE 'Asia/Kolkata' <= NOW()
`); cerr != nil {
					fmt.Printf("Auto check-out sweep failed: %v\n", cerr)
				} else if n := ct.RowsAffected(); n > 0 {
					fmt.Printf("Auto check-out sweep: completed %d stay(s)\n", n)
				}

				tag, err := h.db.Exec(ctx, `
                    UPDATE bookings
                    SET status = 'cancelled', cancelled_at = NOW(),
                        cancellation_reason = 'Expired — payment not completed', updated_at = NOW()
                    WHERE status = 'pending'
                      AND created_at <= NOW() - INTERVAL '`+fmt.Sprintf("%d", pendingHoldMinutes)+` minutes'
                `)
				if err != nil {
					fmt.Printf("Booking expiry sweep failed: %v\n", err)
				} else if n := tag.RowsAffected(); n > 0 {
					fmt.Printf("Booking expiry sweep: cancelled %d unpaid booking(s)\n", n)
				}
			}
		}
	}()
}

// sendPaymentReminders nudges guests who've had a pending booking sitting
// unpaid for a few minutes — a single push partway through the hold window,
// well before it actually expires and its dates release (pendingHoldMinutes
// above). payment_reminder_sent stops it firing more than once per booking.
func (h *Handler) sendPaymentReminders(ctx context.Context) {
	rows, err := h.db.Query(ctx, `
        UPDATE bookings SET payment_reminder_sent = true
        WHERE status = 'pending' AND payment_reminder_sent = false
          AND created_at <= NOW() - INTERVAL '5 minutes'
        RETURNING user_id, booking_ref
    `)
	if err != nil {
		fmt.Printf("Payment reminder sweep failed: %v\n", err)
		return
	}

	type due struct{ userID, ref string }
	var pending []due
	for rows.Next() {
		var d due
		if rows.Scan(&d.userID, &d.ref) == nil {
			pending = append(pending, d)
		}
	}
	rows.Close()

	for _, d := range pending {
		notify.SendToUser(h.db, d.userID,
			"Complete your payment ⏰",
			fmt.Sprintf("Your booking %s is still pending payment — finish it soon before the tent's dates are released.", d.ref),
			"payment",
		)
	}
}

// AdditionalGuest is one guest beyond the primary (booking) guest — their
// name and phone are captured at booking time so staff and the guest's own
// email/WhatsApp/QR screen can identify everyone in the party, not just
// whoever paid.
type AdditionalGuest struct {
	Name  string `json:"name"`
	Phone string `json:"phone"`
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
	ID           uuid.UUID `json:"id"`
	BookingRef   string    `json:"booking_ref"`
	UserID       uuid.UUID `json:"user_id"`
	TentID       uuid.UUID `json:"tent_id"`
	CheckInDate  time.Time `json:"check_in_date"`
	CheckOutDate time.Time `json:"check_out_date"`
	CheckInTime  string    `json:"check_in_time"`
	CheckOutTime string    `json:"check_out_time"`
	Nights       int       `json:"nights"`
	Guests       int       `json:"guests"`
	BaseAmount   float64   `json:"base_amount"`
	CGSTAmount   float64   `json:"cgst_amount"`
	SGSTAmount   float64   `json:"sgst_amount"`
	GSTRate      float64   `json:"gst_rate"`
	TotalAmount  float64   `json:"total_amount"`
	// CouponCode/DiscountAmount reflect what was actually applied to this
	// room's charge — DiscountAmount is 0 (CouponCode nil) when none was.
	CouponCode     *string `json:"coupon_code,omitempty"`
	DiscountAmount float64 `json:"discount_amount"`
	// DisplayCurrency/ExchangeRate/ForeignAmount are a booking-time snapshot
	// for foreign guests — the actual Razorpay charge is always TotalAmount
	// in INR; these are only what the guest was shown. See migration 017.
	DisplayCurrency  string            `json:"display_currency"`
	ExchangeRate     float64           `json:"exchange_rate"`
	ForeignAmount    *float64          `json:"foreign_amount,omitempty"`
	Status           string            `json:"status"`
	SpecialRequest   string            `json:"special_request"`
	QRToken          string            `json:"qr_token,omitempty"`
	AdditionalGuests []AdditionalGuest `json:"additional_guests"`
	CreatedAt        time.Time         `json:"created_at"`
	// Children traveling with the party — see childFeePerHead. Only the
	// primary (first) room in a multi-room booking carries the fee; the
	// counts themselves are informational on every room.
	ChildrenUnder5 int        `json:"children_under5"`
	ChildrenAbove5 int        `json:"children_above5"`
	ChildFee       float64    `json:"child_fee"`
	CheckedInAt    *time.Time `json:"checked_in_at,omitempty"`

	// Set only when this booking was created as part of a multi-room
	// "Rooms & Guests" checkout (room_count > 1) — see migration 018. All
	// rooms in the group share GroupID; RoomCount and GroupTotalAmount are
	// only populated on the primary (first) room's response so the app knows
	// what it's actually being charged before payment. A plain single-room
	// booking (the common case) leaves all three nil/zero, unchanged from
	// before this feature existed.
	GroupID          *string   `json:"group_id,omitempty"`
	RoomCount        int       `json:"room_count,omitempty"`
	GroupTotalAmount *float64  `json:"group_total_amount,omitempty"`
	Rooms            []Booking `json:"rooms,omitempty"`
}

// supportedCurrencies mirrors the exchange_rates table's CHECK constraint,
// in a fixed order so /exchange-rates returns a stable list every call.
var supportedCurrencies = []string{"USD", "EUR", "GBP", "AED"}
var validCurrencies = map[string]bool{"USD": true, "EUR": true, "GBP": true, "AED": true}

// latestExchangeRate returns the most recently recorded INR rate for a
// currency. exchange_rates is append-only (see migration 017) so this is
// always "today's" rate without ever mutating a historical booking's own
// frozen snapshot.
func latestExchangeRate(db *pgxpool.Pool, currency string) (float64, error) {
	var rate float64
	err := db.QueryRow(context.Background(), `
		SELECT rate_to_inr FROM exchange_rates
		WHERE currency = $1 ORDER BY created_at DESC LIMIT 1
	`, currency).Scan(&rate)
	return rate, err
}

// gstRateForTent returns the GST rate (as a percentage, e.g. 12 or 18) for a
// tent based on its per-night price — India's hotel-accommodation slab:
// under ₹7,500/night is 12%, ₹7,500/night or above is 18%. Checked against
// the nightly rate, not the total stay cost, per the actual rule.
func gstRateForTent(pricePerDay float64) float64 {
	if pricePerDay < 7500 {
		return 12
	}
	return 18
}

type CreateBookingRequest struct {
	TentID           string            `json:"tent_id"          binding:"required"`
	CheckIn          string            `json:"check_in"         binding:"required"`
	CheckOut         string            `json:"check_out"        binding:"required"`
	Guests           int               `json:"guests"           binding:"required,min=1"`
	SpecialRequest   string            `json:"special_request"`
	AdditionalGuests []AdditionalGuest `json:"additional_guests"`
	// Currency the guest was shown a converted price in — e.g. "USD". Blank
	// or "INR" means no conversion; the booking still always charges INR.
	Currency string `json:"currency"`
	// How many tents to book in this one checkout — the "Rooms & Guests"
	// picker's Rooms stepper. Blank/0 means 1 (a normal single-tent
	// booking); capped at 5. TentID is always the guest's preferred/tapped
	// tent — when RoomCount > 1 we also auto-allocate that many more
	// available tents of the same type for the same dates.
	RoomCount int `json:"room_count"`
	// Optional coupon code applied at checkout — re-validated server-side
	// (never trust the discount the client shows) before it affects the
	// actual charge.
	CouponCode string `json:"coupon_code"`
	// Children traveling with the party. Under-5s are free and only kept
	// for the record; above-5s each add childFeePerHead to the charge —
	// once per booking, not per night and not split across rooms.
	ChildrenUnder5 int `json:"children_under5"`
	ChildrenAbove5 int `json:"children_above5"`
}

// childFeePerHead is the flat, one-time charge for each child above 5
// years old traveling with the party. Children 5 and under are free.
const childFeePerHead = 500.0

// validateAdditionalGuests checks that exactly (guests-1) additional guests
// were provided — the primary guest is whoever is booking, so a party of 2
// needs 1 additional guest, not 2 — and that each has a usable name and
// phone. Blank/whitespace-only entries are rejected here rather than stored
// as empty strings that would render as blank rows on the QR screen, email,
// and WhatsApp message.
func validateAdditionalGuests(guests []AdditionalGuest, totalGuests int) ([]AdditionalGuest, string) {
	if guests == nil {
		guests = []AdditionalGuest{}
	}
	want := totalGuests - 1
	if len(guests) != want {
		if want <= 0 {
			return nil, "" // solo booking — extra entries would be ignored below anyway
		}
		return nil, fmt.Sprintf("Provide details for all %d additional guest(s)", want)
	}
	cleaned := make([]AdditionalGuest, len(guests))
	for i, g := range guests {
		name := strings.TrimSpace(g.Name)
		phone := strings.TrimSpace(g.Phone)
		if name == "" || phone == "" {
			return nil, fmt.Sprintf("Guest %d needs both a name and a phone number", i+2)
		}
		cleaned[i] = AdditionalGuest{Name: name, Phone: phone}
	}
	return cleaned, ""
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

// GetExchangeRates is the public read of today's rates, so the app can show
// a guest their converted price before booking. GET /api/v1/exchange-rates
func (h *Handler) GetExchangeRates(c *gin.Context) {
	rates := []gin.H{{"currency": "INR", "rate_to_inr": 1.0}}
	for _, cur := range supportedCurrencies {
		if rate, err := latestExchangeRate(h.db, cur); err == nil {
			rates = append(rates, gin.H{"currency": cur, "rate_to_inr": rate})
		}
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": rates})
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
        WHERE tent_id = $1 AND `+notExpiredClause+`
          AND check_in_date < $3 AND check_out_date > $2
    `, q.TentID, checkIn, checkOut).Scan(&booked)
	nights := int(checkOut.Sub(checkIn).Hours() / 24)
	c.JSON(http.StatusOK, gin.H{"success": true, "data": gin.H{
		"available": booked == 0,
		"nights":    nights,
	}})
}

// GetCalendarAvailability returns, for every day in the requested month, how
// many tents of the same type as :id are still free — the real per-day
// signal the booking calendar colors green ("plenty free"), yellow ("few
// remain"), or red ("fully booked") instead of guessing.
// GET /api/v1/tents/:id/day-availability?month=YYYY-MM
func (h *Handler) GetCalendarAvailability(c *gin.Context) {
	id := c.Param("id")
	month := c.Query("month")
	monthStart, err := time.Parse("2006-01", month)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": "Provide month as YYYY-MM"})
		return
	}
	monthEnd := monthStart.AddDate(0, 1, 0)

	ctx := context.Background()
	var tentType string
	if err := h.db.QueryRow(ctx, `SELECT type FROM tents WHERE id = $1`, id).Scan(&tentType); err != nil {
		c.JSON(http.StatusNotFound, gin.H{"success": false, "error": "Tent not found"})
		return
	}

	var total int
	h.db.QueryRow(ctx, `SELECT COUNT(*) FROM tents WHERE type = $1 AND is_active = true`, tentType).Scan(&total)

	// Every booking of this tent type that overlaps the month at all —
	// per-day occupancy below is computed in Go from these ranges rather
	// than a day-by-day SQL scan.
	rows, err := h.db.Query(ctx, `
        SELECT check_in_date, check_out_date FROM bookings
        WHERE tent_id IN (SELECT id FROM tents WHERE type = $1)
          AND `+notExpiredClause+`
          AND check_in_date < $3 AND check_out_date > $2
    `, tentType, monthStart, monthEnd)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "error": "Failed to load availability"})
		return
	}
	type span struct{ in, out time.Time }
	var spans []span
	for rows.Next() {
		var in, out time.Time
		if err := rows.Scan(&in, &out); err == nil {
			spans = append(spans, span{in, out})
		}
	}
	rows.Close()

	daysInMonth := monthEnd.Sub(monthStart).Hours() / 24
	days := make([]gin.H, 0, int(daysInMonth))
	for d := monthStart; d.Before(monthEnd); d = d.AddDate(0, 0, 1) {
		booked := 0
		for _, s := range spans {
			if d.Before(s.out) && !d.Before(s.in) {
				booked++
			}
		}
		free := total - booked
		if free < 0 {
			free = 0
		}
		status := "available"
		if total == 0 || free == 0 {
			status = "booked"
		} else if free < total {
			status = "limited"
		}
		days = append(days, gin.H{
			"date":   d.Format("2006-01-02"),
			"total":  total,
			"booked": booked,
			"free":   free,
			"status": status,
		})
	}

	c.JSON(http.StatusOK, gin.H{"success": true, "data": days})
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

	// Check-in is fixed at 11:00 AM IST, so a booking for today is only
	// allowed until then; anything earlier is rejected outright.
	nowIST := time.Now().In(stay.IST)
	todayIST := time.Date(nowIST.Year(), nowIST.Month(), nowIST.Day(), 0, 0, 0, 0, time.UTC)
	if checkIn.Before(todayIST) {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": "That check-in date has already passed. Please choose today or a later date."})
		return
	}

	additionalGuests, guestErr := validateAdditionalGuests(req.AdditionalGuests, req.Guests)
	if guestErr != "" {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": guestErr})
		return
	}

	// Fetch user email + name for confirmation email
	var guestName, guestEmail string
	var emailVerified bool
	h.db.QueryRow(context.Background(),
		`SELECT name, email, email_verified FROM users WHERE id = $1`, userID,
	).Scan(&guestName, &guestEmail, &emailVerified)
	if !emailVerified {
		c.JSON(http.StatusForbidden, gin.H{
			"success": false,
			"error":   "Please verify your email before booking. Check your inbox for the verification code.",
		})
		return
	}

	var tent Tent
	err := h.db.QueryRow(context.Background(), `
        SELECT id, tent_number, type, price_per_day, capacity, is_active FROM tents WHERE id = $1
    `, req.TentID).Scan(&tent.ID, &tent.TentNumber, &tent.Type, &tent.PricePerDay, &tent.Capacity, &tent.IsActive)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"success": false, "error": "Tent not found"})
		return
	}
	if !tent.IsActive {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": "Tent not available"})
		return
	}

	// "Rooms" from the Rooms & Guests picker — how many tents of this type to
	// book in one go. Blank/0 is a normal single-tent booking; capped at 5.
	roomCount := req.RoomCount
	if roomCount < 1 {
		roomCount = 1
	}
	if roomCount > 5 {
		roomCount = 5
	}
	if req.Guests > tent.Capacity*roomCount {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": fmt.Sprintf(
			"%d room(s) of this type hold at most %d guest(s) total", roomCount, tent.Capacity*roomCount)})
		return
	}

	// Allocate roomCount available tents of the same type for these dates,
	// preferring the tent the guest actually tapped so it's always included
	// when available. A plain single-room booking (roomCount=1) just
	// allocates that one tent, identical to the old behaviour.
	ctx := context.Background()
	rows, err := h.db.Query(ctx, `
        SELECT id, tent_number, type, price_per_day, capacity FROM tents
        WHERE type = $1 AND is_active = true
          AND id NOT IN (
              SELECT tent_id FROM bookings
              WHERE `+notExpiredClause+` AND check_in_date < $3 AND check_out_date > $2
          )
        ORDER BY (id::text = $4) DESC, tent_number ASC
        LIMIT $5
    `, tent.Type, checkIn, checkOut, req.TentID, roomCount)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "error": "Failed to check availability"})
		return
	}
	var allocated []Tent
	for rows.Next() {
		var t Tent
		if err := rows.Scan(&t.ID, &t.TentNumber, &t.Type, &t.PricePerDay, &t.Capacity); err == nil {
			allocated = append(allocated, t)
		}
	}
	rows.Close()
	if len(allocated) < roomCount {
		msg := "Tent not available for selected dates"
		if roomCount > 1 {
			msg = fmt.Sprintf("Only %d of %d requested rooms are available for these dates", len(allocated), roomCount)
		}
		c.JSON(http.StatusConflict, gin.H{"success": false, "error": msg})
		return
	}

	nights := int(checkOut.Sub(checkIn).Hours() / 24)

	// Coupon — re-validated here regardless of what the client showed, since
	// that's just a preview. A code that's expired/exhausted/wrong by the
	// time the booking is actually created is silently dropped (0 discount)
	// rather than failing the whole booking over a coupon glitch.
	var appliedCoupon coupons.Coupon
	var couponApplied bool
	if req.CouponCode != "" {
		appliedCoupon, couponApplied = coupons.Lookup(h.db, req.CouponCode)
	}
	totalPreTaxBase := 0.0
	for _, rt := range allocated {
		totalPreTaxBase += float64(nights) * rt.PricePerDay
	}
	totalDiscount := 0.0
	if couponApplied {
		totalDiscount = coupons.Discount(appliedCoupon, totalPreTaxBase)
	}

	// Split the total guest count across rooms as evenly as possible — the
	// first (remainder) rooms get one extra guest. Only the first (primary)
	// room keeps the full named additional-guest roster; the app doesn't yet
	// collect per-room guest assignment, so the other rooms just carry their
	// headcount.
	base := req.Guests / roomCount
	rem := req.Guests % roomCount
	perRoomGuests := make([]int, roomCount)
	for i := range perRoomGuests {
		perRoomGuests[i] = base
		if i < rem {
			perRoomGuests[i]++
		}
	}

	// Foreign-currency preview: frozen at booking time (see migration 017),
	// looked up once and applied per-room below so each room's own
	// foreign_amount still sums correctly to the group's foreign total.
	displayCurrency := strings.ToUpper(strings.TrimSpace(req.Currency))
	exchangeRate := 1.0
	haveForeign := false
	if displayCurrency != "" && displayCurrency != "INR" {
		if !validCurrencies[displayCurrency] {
			c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": "Unsupported currency"})
			return
		}
		rate, err := latestExchangeRate(h.db, displayCurrency)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"success": false, "error": "Exchange rate unavailable for " + displayCurrency})
			return
		}
		exchangeRate = rate
		haveForeign = true
	} else {
		displayCurrency = "INR"
	}

	var groupID *uuid.UUID
	if roomCount > 1 {
		g := uuid.New()
		groupID = &g
	}

	tx, err := h.db.Begin(ctx)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "error": "Failed to start booking"})
		return
	}
	defer tx.Rollback(ctx)

	// Capped at 2 each, mirroring the app's stepper limit — enforced here too
	// so a client that skips the app UI can't add more.
	if req.ChildrenUnder5 > 2 {
		req.ChildrenUnder5 = 2
	}
	if req.ChildrenAbove5 > 2 {
		req.ChildrenAbove5 = 2
	}

	// Child fee is untaxed and charged once for the whole party — attached
	// only to the primary (first) room's total below, not split or
	// duplicated across rooms in a multi-room booking.
	childFee := float64(req.ChildrenAbove5) * childFeePerHead

	bookings := make([]Booking, 0, roomCount)
	for i, rt := range allocated {
		roomGuests := perRoomGuests[i]
		roomAdditionalGuests := []AdditionalGuest{}
		if i == 0 {
			roomAdditionalGuests = additionalGuests
		}
		roomAdditionalGuestsJSON, _ := json.Marshal(roomAdditionalGuests)

		roomBase := float64(nights) * rt.PricePerDay
		// This room's share of the coupon discount, proportional to its
		// share of the pre-tax total — so tax is computed on the actually
		// discounted amount, not the sticker price.
		roomDiscount := 0.0
		if totalDiscount > 0 && totalPreTaxBase > 0 {
			roomDiscount = totalDiscount * (roomBase / totalPreTaxBase)
		}
		roomTaxableBase := roomBase - roomDiscount
		roomGSTRate := gstRateForTent(rt.PricePerDay)
		roomCGST := roomTaxableBase * roomGSTRate / 100 / 2
		roomSGST := roomTaxableBase * roomGSTRate / 100 / 2
		roomChildFee := 0.0
		roomChildrenUnder5 := 0
		roomChildrenAbove5 := 0
		if i == 0 {
			roomChildFee = childFee
			roomChildrenUnder5 = req.ChildrenUnder5
			roomChildrenAbove5 = req.ChildrenAbove5
		}
		roomTotal := roomTaxableBase + roomCGST + roomSGST + roomChildFee

		var roomForeign *float64
		if haveForeign {
			amt := roomTotal / exchangeRate
			roomForeign = &amt
		}

		newID := uuid.New()
		qrToken := generateQRToken(newID.String())
		bookingRef := fmt.Sprintf("KMB-%d-%s", time.Now().Year(),
			strings.ToUpper(strings.ReplaceAll(newID.String(), "-", "")[:8]))

		var couponCodeParam *string
		if couponApplied {
			couponCodeParam = &appliedCoupon.Code
		}

		var b Booking
		var additionalGuestsRaw []byte
		err = tx.QueryRow(ctx, `
            INSERT INTO bookings (id, booking_ref, user_id, tent_id, check_in_date, check_out_date,
                nights, guests, base_amount, cgst_amount, sgst_amount, gst_rate, total_amount,
                display_currency, exchange_rate, foreign_amount,
                status, special_request, qr_token, additional_guests, group_id,
                coupon_code, discount_amount, children_under5, children_above5, child_fee,
                created_at, updated_at)
            VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,'pending',$17,$18,$19::jsonb,$20,$21,$22,$23,$24,$25,NOW(),NOW())
            RETURNING id, booking_ref, user_id, tent_id, check_in_date, check_out_date,
                nights, guests, base_amount, cgst_amount, sgst_amount, gst_rate, total_amount,
                display_currency, exchange_rate, foreign_amount,
                status, special_request, qr_token, additional_guests,
                coupon_code, discount_amount, children_under5, children_above5, child_fee, created_at
        `, newID, bookingRef, userID, rt.ID, checkIn, checkOut,
			nights, roomGuests, roomBase, roomCGST, roomSGST, roomGSTRate, roomTotal,
			displayCurrency, exchangeRate, roomForeign,
			req.SpecialRequest, qrToken, string(roomAdditionalGuestsJSON), groupID,
			couponCodeParam, roomDiscount, roomChildrenUnder5, roomChildrenAbove5, roomChildFee,
		).Scan(&b.ID, &b.BookingRef, &b.UserID, &b.TentID, &b.CheckInDate, &b.CheckOutDate,
			&b.Nights, &b.Guests, &b.BaseAmount, &b.CGSTAmount, &b.SGSTAmount, &b.GSTRate, &b.TotalAmount,
			&b.DisplayCurrency, &b.ExchangeRate, &b.ForeignAmount,
			&b.Status, &b.SpecialRequest, &b.QRToken,
			&additionalGuestsRaw,
			&b.CouponCode, &b.DiscountAmount, &b.ChildrenUnder5, &b.ChildrenAbove5, &b.ChildFee, &b.CreatedAt)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"success": false, "error": "Failed to create booking: " + err.Error()})
			return
		}
		_ = json.Unmarshal(additionalGuestsRaw, &b.AdditionalGuests)
		b.CheckInTime = stay.CheckInClock
		b.CheckOutTime = stay.CheckOutClock
		bookings = append(bookings, b)
	}

	// One usage per checkout, not per room — a 3-room booking with a coupon
	// still only counts as one redemption against max_uses.
	if couponApplied {
		coupons.MarkUsed(ctx, tx, appliedCoupon.Code)
	}

	if err := tx.Commit(ctx); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "error": "Failed to create booking"})
		return
	}

	primary := bookings[0]
	if roomCount > 1 {
		groupIDStr := groupID.String()
		primary.GroupID = &groupIDStr
		primary.RoomCount = roomCount
		groupTotal := 0.0
		for _, b := range bookings {
			groupTotal += b.TotalAmount
		}
		primary.GroupTotalAmount = &groupTotal
		primary.Rooms = bookings[1:]
	}

	// Save in-app notification
	notify.SendToUser(h.db, userID,
		"Booking Created",
		fmt.Sprintf("Your booking %s is created. Complete payment to confirm.", primary.BookingRef),
		"booking",
	)

	// Send one booking confirmation email per room — each room has its own
	// QR token for check-in, so each needs its own email.
	go func() {
		if guestEmail == "" {
			return
		}
		for i, b := range bookings {
			emailData := mailer.BookingEmailData{
				GuestName:   guestName,
				BookingRef:  b.BookingRef,
				TentName:    allocated[i].TentNumber,
				TentType:    allocated[i].Type,
				CheckIn:     b.CheckInDate.Format("02 Jan 2006") + ", " + stay.CheckInLabel,
				CheckOut:    b.CheckOutDate.Format("02 Jan 2006") + ", " + stay.CheckOutLabel,
				Nights:      b.Nights,
				BaseAmount:  b.BaseAmount,
				CGSTAmount:  b.CGSTAmount,
				SGSTAmount:  b.SGSTAmount,
				GSTRate:     b.GSTRate,
				TotalAmount: b.TotalAmount,
				BookingDate: b.CreatedAt.Format("02 Jan 2006"),
			}
			if err := h.mailer.SendBookingConfirmation(guestEmail, emailData); err != nil {
				fmt.Printf("Booking email failed for %s: %v\n", guestEmail, err)
			} else {
				fmt.Printf("Booking confirmation sent to %s\n", guestEmail)
			}
		}
	}()

	c.JSON(http.StatusCreated, gin.H{"success": true, "message": "Booking created. Complete payment to confirm.", "data": primary})
}

func (h *Handler) MyBookings(c *gin.Context) {
	userID := c.GetString("user_id")
	// Bounded, request-scoped context: this is the app's most frequently
	// polled endpoint (the app checks it on a timer), so if the connection
	// pool is ever under pressure this fails fast with a normal error
	// instead of blocking the request indefinitely — context.Background()
	// has no deadline and doesn't cancel when the caller disconnects.
	ctx, cancel := context.WithTimeout(c.Request.Context(), 8*time.Second)
	defer cancel()
	rows, err := h.db.Query(ctx, `
        SELECT id, booking_ref, user_id, tent_id, check_in_date, check_out_date,
               nights, guests, base_amount, cgst_amount, sgst_amount, gst_rate, total_amount,
               display_currency, exchange_rate, foreign_amount,
               status, special_request, COALESCE(qr_token,''), additional_guests, created_at,
               children_under5, children_above5, child_fee, checked_in_at
        FROM bookings WHERE user_id = $1 ORDER BY created_at DESC
    `, userID)
	if err != nil {
		log.Printf("MyBookings query failed for user %s: %v", userID, err)
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "error": "Failed to fetch bookings"})
		return
	}
	defer rows.Close()
	var bookings []Booking
	for rows.Next() {
		var b Booking
		var additionalGuestsRaw []byte
		if err := rows.Scan(&b.ID, &b.BookingRef, &b.UserID, &b.TentID,
			&b.CheckInDate, &b.CheckOutDate, &b.Nights, &b.Guests,
			&b.BaseAmount, &b.CGSTAmount, &b.SGSTAmount, &b.GSTRate, &b.TotalAmount,
			&b.DisplayCurrency, &b.ExchangeRate, &b.ForeignAmount,
			&b.Status, &b.SpecialRequest, &b.QRToken,
			&additionalGuestsRaw, &b.CreatedAt,
			&b.ChildrenUnder5, &b.ChildrenAbove5, &b.ChildFee, &b.CheckedInAt); err != nil {
			continue
		}
		_ = json.Unmarshal(additionalGuestsRaw, &b.AdditionalGuests)
		b.CheckInTime = stay.CheckInClock
		b.CheckOutTime = stay.CheckOutClock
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
	var additionalGuestsRaw []byte
	err := h.db.QueryRow(context.Background(), `
        SELECT id, booking_ref, user_id, tent_id, check_in_date, check_out_date,
               nights, guests, base_amount, cgst_amount, sgst_amount, gst_rate, total_amount,
               display_currency, exchange_rate, foreign_amount,
               status, special_request, COALESCE(qr_token,''), additional_guests, created_at,
               children_under5, children_above5, child_fee, checked_in_at
        FROM bookings WHERE id = $1 AND user_id = $2
    `, id, userID).Scan(&b.ID, &b.BookingRef, &b.UserID, &b.TentID,
		&b.CheckInDate, &b.CheckOutDate, &b.Nights, &b.Guests,
		&b.BaseAmount, &b.CGSTAmount, &b.SGSTAmount, &b.GSTRate, &b.TotalAmount,
		&b.DisplayCurrency, &b.ExchangeRate, &b.ForeignAmount,
		&b.Status, &b.SpecialRequest, &b.QRToken,
		&additionalGuestsRaw, &b.CreatedAt,
		&b.ChildrenUnder5, &b.ChildrenAbove5, &b.ChildFee, &b.CheckedInAt)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"success": false, "error": "Booking not found"})
		return
	}
	_ = json.Unmarshal(additionalGuestsRaw, &b.AdditionalGuests)
	b.CheckInTime = stay.CheckInClock
	b.CheckOutTime = stay.CheckOutClock
	c.JSON(http.StatusOK, gin.H{"success": true, "data": b})
}

// GetQRCode returns the QR token for a confirmed booking (used for check-in)
func (h *Handler) GetQRCode(c *gin.Context) {
	userID := c.GetString("user_id")
	id := c.Param("id")

	var bookingRef, status, qrToken string
	var additionalGuestsRaw []byte
	err := h.db.QueryRow(context.Background(), `
		SELECT booking_ref, status, COALESCE(qr_token,''), additional_guests
		FROM bookings WHERE id = $1 AND user_id = $2
	`, id, userID).Scan(&bookingRef, &status, &qrToken, &additionalGuestsRaw)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"success": false, "error": "Booking not found"})
		return
	}
	if status != "confirmed" {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": "QR code only available for confirmed bookings"})
		return
	}
	var additionalGuests []AdditionalGuest
	_ = json.Unmarshal(additionalGuestsRaw, &additionalGuests)

	// The QR encodes the raw token, nothing else. It previously wrapped this
	// in a "http://localhost:8082/..." URL — a port from before this server
	// moved to 9090, and "localhost" is meaningless scanned from any device
	// other than this one. The admin desk's lookup takes a bare token
	// directly (see LookupByToken), and this is exactly what the booking
	// confirmation email/WhatsApp QR already encode, so all three sources
	// are now identical instead of two formats that happened to both work.
	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data": gin.H{
			"booking_ref":       bookingRef,
			"qr_token":          qrToken,
			"qr_content":        qrToken,
			"status":            status,
			"additional_guests": additionalGuests,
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
	quote := refund.Evaluate(paidAmount, stay.CheckInAt(checkIn), time.Now())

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

	// ── Booking is cancelled from here on. The refund, if any, is NOT sent to
	// the gateway yet — it sits as a pending row until an admin approves it
	// from the console (internal/refund Approve/Reject). ──────────────────
	resp := gin.H{
		"booking_id":              id,
		"booking_ref":             bookingRef,
		"status":                  "cancelled",
		"refunded":                false,
		"refund_pending_approval": false,
		"refund_amount":           0.0,
		"amount_paid":             quote.AmountPaid,
		"cancellation_fee":        quote.CancellationFee,
		"paid_online":             pay != nil,
		"policy_label":            quote.PolicyLabel,
		"message":                 quote.Message,
	}

	if refundID != "" {
		rec, err := h.refunds.GetByID(ctx, refundID, "")
		if err == nil {
			resp["refund_pending_approval"] = true
			resp["refund_amount"] = rec.Amount
			resp["refund_id"] = rec.ID
			resp["refund_status"] = rec.Status
			resp["expected_days_min"] = rec.ExpectedDaysMin
			resp["expected_days_max"] = rec.ExpectedDaysMax
			resp["message"] = rec.Message
			resp["refund"] = rec

			go h.refunds.NotifyPendingApproval(context.Background(), userID, rec)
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
			CheckIn:    checkIn.Format("02 Jan 2006") + ", " + stay.CheckInLabel,
			CheckOut:   checkOut.Format("02 Jan 2006") + ", " + stay.CheckOutLabel,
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
