package payment

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/kumbh/capsule-booking/internal/mailer"
	"github.com/kumbh/capsule-booking/internal/notify"
	"github.com/kumbh/capsule-booking/internal/stay"
	"github.com/kumbh/capsule-booking/internal/whatsapp"
	razorpay "github.com/razorpay/razorpay-go"
)

// AdditionalGuest mirrors booking.AdditionalGuest. Duplicated rather than
// imported — same pattern as mailer's *EmailData types already duplicating
// booking fields — so this package doesn't need a dependency on booking just
// to read a JSONB column back out.
type AdditionalGuest struct {
	Name  string `json:"name"`
	Phone string `json:"phone"`
}

func toMailerGuests(gs []AdditionalGuest) []mailer.GuestInfo {
	out := make([]mailer.GuestInfo, len(gs))
	for i, g := range gs {
		out[i] = mailer.GuestInfo{Name: g.Name, Phone: g.Phone}
	}
	return out
}

func toWhatsAppGuests(gs []AdditionalGuest) []whatsapp.GuestInfo {
	out := make([]whatsapp.GuestInfo, len(gs))
	for i, g := range gs {
		out[i] = whatsapp.GuestInfo{Name: g.Name, Phone: g.Phone}
	}
	return out
}

type Handler struct {
	db       *pgxpool.Pool
	mailer   *mailer.Mailer
	whatsapp *whatsapp.Client // nil when WhatsApp isn't configured — every send site checks for that
}

func NewHandler(db *pgxpool.Pool, m *mailer.Mailer, wa *whatsapp.Client) *Handler {
	return &Handler{db: db, mailer: m, whatsapp: wa}
}

type VerifyPaymentRequest struct {
	RazorpayOrderID   string `json:"razorpay_order_id"   binding:"required"`
	RazorpayPaymentID string `json:"razorpay_payment_id" binding:"required"`
	RazorpaySignature string `json:"razorpay_signature"  binding:"required"`
}

func (h *Handler) CreateOrder(c *gin.Context) {
	userID := c.GetString("user_id")
	bookingID := c.Param("booking_id")

	var totalAmount float64
	var status string
	var groupID *string
	err := h.db.QueryRow(context.Background(), `
        SELECT total_amount, status, group_id::text FROM bookings WHERE id = $1 AND user_id = $2
    `, bookingID, userID).Scan(&totalAmount, &status, &groupID)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"success": false, "error": "Booking not found"})
		return
	}
	if status == "confirmed" {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": "Booking already paid"})
		return
	}
	if status == "cancelled" {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": "Cannot pay for cancelled booking"})
		return
	}

	// A multi-room booking (see migration 018) is several booking rows
	// sharing group_id — the guest pays for all of them as one Razorpay
	// order, keyed off this one (primary) booking row.
	if groupID != nil {
		if err := h.db.QueryRow(context.Background(), `
            SELECT COALESCE(SUM(total_amount), 0) FROM bookings
            WHERE group_id = $1 AND user_id = $2
        `, *groupID, userID).Scan(&totalAmount); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"success": false, "error": "Failed to total the group booking"})
			return
		}
	}

	client := razorpay.NewClient(
		os.Getenv("RAZORPAY_KEY_ID"),
		os.Getenv("RAZORPAY_KEY_SECRET"),
	)

	amountPaise := int(totalAmount * 100)
	body, err := client.Order.Create(map[string]interface{}{
		"amount":   amountPaise,
		"currency": "INR",
		"receipt":  bookingID,
	}, nil)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "error": "Failed to create Razorpay order"})
		return
	}

	razorpayOrderID := fmt.Sprintf("%v", body["id"])

	_, err = h.db.Exec(context.Background(), `
        INSERT INTO payments (id, booking_id, user_id, razorpay_order_id, amount, currency, status, created_at, updated_at)
        VALUES ($1, $2, $3, $4, $5, 'INR', 'pending', NOW(), NOW())
        ON CONFLICT (razorpay_order_id) DO UPDATE SET status = 'pending', updated_at = NOW()
    `, uuid.New(), bookingID, userID, razorpayOrderID, totalAmount)
	if err != nil {
		fmt.Printf("Failed to save payment: %v\n", err)
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data": gin.H{
			"razorpay_order_id": razorpayOrderID,
			"amount":            amountPaise,
			"currency":          "INR",
			"booking_id":        bookingID,
			"key_id":            os.Getenv("RAZORPAY_KEY_ID"),
		},
	})
}

func (h *Handler) VerifyPayment(c *gin.Context) {
	var req VerifyPaymentRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": err.Error()})
		return
	}

	secret := os.Getenv("RAZORPAY_KEY_SECRET")
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(req.RazorpayOrderID + "|" + req.RazorpayPaymentID))
	if hex.EncodeToString(mac.Sum(nil)) != req.RazorpaySignature {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": "Invalid payment signature"})
		return
	}

	var bookingID uuid.UUID
	var userID string
	err := h.db.QueryRow(context.Background(), `
        SELECT booking_id, user_id FROM payments WHERE razorpay_order_id = $1
    `, req.RazorpayOrderID).Scan(&bookingID, &userID)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"success": false, "error": "Order not found"})
		return
	}

	// A multi-room booking (migration 018) is several rows sharing group_id —
	// confirm every room in the group together, not just this payment's own
	// (primary) booking row.
	var groupID *string
	h.db.QueryRow(context.Background(), `SELECT group_id::text FROM bookings WHERE id = $1`, bookingID).Scan(&groupID)

	if groupID != nil {
		_, err = h.db.Exec(context.Background(), `
            UPDATE bookings SET status = 'confirmed', updated_at = NOW() WHERE group_id = $1
        `, *groupID)
	} else {
		_, err = h.db.Exec(context.Background(), `
            UPDATE bookings SET status = 'confirmed', updated_at = NOW() WHERE id = $1
        `, bookingID)
	}
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "error": "Failed to confirm booking"})
		return
	}

	// All booking IDs this payment covers — just the one, unless it's a
	// group, in which case every room confirmed above needs its own
	// confirmation email/WhatsApp (each has its own QR check-in code).
	bookingIDs := []uuid.UUID{bookingID}
	if groupID != nil {
		bookingIDs = bookingIDs[:0]
		rows, err := h.db.Query(context.Background(), `SELECT id FROM bookings WHERE group_id = $1`, *groupID)
		if err == nil {
			for rows.Next() {
				var id uuid.UUID
				if rows.Scan(&id) == nil {
					bookingIDs = append(bookingIDs, id)
				}
			}
			rows.Close()
		}
		if len(bookingIDs) == 0 {
			bookingIDs = []uuid.UUID{bookingID}
		}
	}

	// Foreign Exchange Gain/Loss (Phase 3): for a booking quoted in a foreign
	// currency, snapshot the rate at the moment payment actually clears so
	// it can be compared against the rate the guest was originally quoted
	// at booking time. Informational only — the guest is always actually
	// charged totalAmount in INR either way.
	for _, id := range bookingIDs {
		var displayCurrency string
		var roomTotal float64
		if err := h.db.QueryRow(context.Background(), `
            SELECT display_currency, total_amount FROM bookings WHERE id = $1
        `, id).Scan(&displayCurrency, &roomTotal); err == nil && displayCurrency != "INR" {
			var settlementRate float64
			if err := h.db.QueryRow(context.Background(), `
                SELECT rate_to_inr FROM exchange_rates
                WHERE currency = $1 ORDER BY created_at DESC LIMIT 1
            `, displayCurrency).Scan(&settlementRate); err == nil {
				settlementForeign := roomTotal / settlementRate
				h.db.Exec(context.Background(), `
                    UPDATE bookings SET settlement_exchange_rate = $1, settlement_foreign_amount = $2
                    WHERE id = $3
                `, settlementRate, settlementForeign, id)
			}
		}
	}

	h.db.Exec(context.Background(), `
        UPDATE payments SET status = 'success', razorpay_payment_id = $1,
        razorpay_signature = $2, updated_at = NOW()
        WHERE razorpay_order_id = $3
    `, req.RazorpayPaymentID, req.RazorpaySignature, req.RazorpayOrderID)

	// Save in-app notification
	notify.SendToUser(h.db, userID,
		"Payment Confirmed! 🎉",
		"Your payment was successful and your tent booking is confirmed.",
		"payment",
	)

	// Send payment success email + WhatsApp message in background — one per
	// room, since each has its own QR check-in code.
	go func() {
		for _, id := range bookingIDs {
			var guestName, guestEmail, guestPhone, tentNumber, tentType, bookingRef, qrToken string
			var checkIn, checkOut time.Time
			var baseAmount, cgstAmount, sgstAmount, gstRate, totalAmount float64
			var nights, guests int
			var additionalGuestsRaw []byte

			err := h.db.QueryRow(context.Background(), `
                            SELECT u.name, u.email, COALESCE(u.phone, ''), t.tent_number, t.type,
                                   bk.booking_ref, bk.check_in_date, bk.check_out_date,
                                   bk.base_amount, bk.cgst_amount, bk.sgst_amount, bk.gst_rate, bk.total_amount,
                                   bk.nights, bk.guests, COALESCE(bk.qr_token, ''), bk.additional_guests
                            FROM bookings bk
                            JOIN users u ON u.id = bk.user_id
                            JOIN tents t ON t.id = bk.tent_id
                            WHERE bk.id = $1
                    `, id).Scan(
				&guestName, &guestEmail, &guestPhone, &tentNumber, &tentType, &bookingRef,
				&checkIn, &checkOut, &baseAmount, &cgstAmount, &sgstAmount, &gstRate, &totalAmount,
				&nights, &guests, &qrToken, &additionalGuestsRaw,
			)
			if err != nil {
				fmt.Printf("Payment confirmation lookup failed: %v\n", err)
				continue
			}

			var additionalGuests []AdditionalGuest
			_ = json.Unmarshal(additionalGuestsRaw, &additionalGuests)

			checkInStr := checkIn.Format("02 Jan 2006") + ", " + stay.CheckInLabel
			checkOutStr := checkOut.Format("02 Jan 2006") + ", " + stay.CheckOutLabel
			paymentDate := time.Now().Format("02 Jan 2006, 3:04 PM")

			if guestEmail != "" {
				emailData := mailer.PaymentEmailData{
					GuestName:        guestName,
					BookingRef:       bookingRef,
					TentName:         tentNumber,
					TentType:         tentType,
					CheckIn:          checkInStr,
					CheckOut:         checkOutStr,
					Nights:           nights,
					Guests:           guests,
					BaseAmount:       baseAmount,
					CGSTAmount:       cgstAmount,
					SGSTAmount:       sgstAmount,
					GSTRate:          gstRate,
					AmountPaid:       totalAmount,
					PaymentID:        req.RazorpayPaymentID,
					PaymentDate:      paymentDate,
					AdditionalGuests: toMailerGuests(additionalGuests),
				}
				emailData.SupportEmail, emailData.SupportPhone = mailer.SupportContact()
				if err := h.mailer.SendPaymentSuccess(guestEmail, emailData); err != nil {
					fmt.Printf("Payment email failed for %s: %v\n", guestEmail, err)
				} else {
					fmt.Printf("Payment success email sent to %s\n", guestEmail)
				}
			}

			if h.whatsapp != nil {
				whatsapp.SendBookingConfirmation(h.whatsapp, whatsapp.BookingMessage{
					Phone:            guestPhone,
					GuestName:        guestName,
					BookingRef:       bookingRef,
					TentName:         tentNumber,
					TentType:         tentType,
					CheckIn:          checkInStr,
					CheckOut:         checkOutStr,
					Nights:           nights,
					Guests:           guests,
					AmountPaid:       totalAmount,
					AdditionalGuests: toWhatsAppGuests(additionalGuests),
				})
			}
		}
	}()

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "Payment verified. Booking confirmed!",
		"data": gin.H{
			"booking_id": bookingID,
			"status":     "confirmed",
		},
	})
}
