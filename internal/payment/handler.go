package payment

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"os"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/kumbh/capsule-booking/internal/mailer"
	"github.com/kumbh/capsule-booking/internal/notify"
	razorpay "github.com/razorpay/razorpay-go"
)

type Handler struct {
	db     *pgxpool.Pool
	mailer *mailer.Mailer
}

func NewHandler(db *pgxpool.Pool, m *mailer.Mailer) *Handler {
	return &Handler{db: db, mailer: m}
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
	err := h.db.QueryRow(context.Background(), `
        SELECT total_amount, status FROM bookings WHERE id = $1 AND user_id = $2
    `, bookingID, userID).Scan(&totalAmount, &status)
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

	_, err = h.db.Exec(context.Background(), `
        UPDATE bookings SET status = 'confirmed', updated_at = NOW() WHERE id = $1
    `, bookingID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "error": "Failed to confirm booking"})
		return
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

	// Send payment success email in background
	go func() {
		var guestName, guestEmail, tentNumber, bookingRef string
		var checkIn, checkOut time.Time
		var totalAmount float64

		err := h.db.QueryRow(context.Background(), `
                        SELECT u.name, u.email, t.tent_number, bk.booking_ref,
                               bk.check_in_date, bk.check_out_date, bk.total_amount
                        FROM bookings bk
                        JOIN users u ON u.id = bk.user_id
                        JOIN tents t ON t.id = bk.tent_id
                        WHERE bk.id = $1
                `, bookingID).Scan(
			&guestName, &guestEmail, &tentNumber, &bookingRef,
			&checkIn, &checkOut, &totalAmount,
		)
		if err != nil || guestEmail == "" {
			fmt.Printf("Payment email skipped: %v\n", err)
			return
		}

		emailData := mailer.PaymentEmailData{
			GuestName:   guestName,
			BookingRef:  bookingRef,
			TentName:    tentNumber,
			CheckIn:     checkIn.Format("02 Jan 2006"),
			CheckOut:    checkOut.Format("02 Jan 2006"),
			AmountPaid:  totalAmount,
			PaymentID:   req.RazorpayPaymentID,
			PaymentDate: time.Now().Format("02 Jan 2006, 3:04 PM"),
		}
		if err := h.mailer.SendPaymentSuccess(guestEmail, emailData); err != nil {
			fmt.Printf("Payment email failed for %s: %v\n", guestEmail, err)
		} else {
			fmt.Printf("Payment success email sent to %s\n", guestEmail)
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
