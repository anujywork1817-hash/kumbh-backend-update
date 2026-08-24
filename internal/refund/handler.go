package refund

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"
)

type Handler struct {
	svc *Service
}

func NewHandler(svc *Service) *Handler {
	return &Handler{svc: svc}
}

// ─── Guest: preview ───────────────────────────────────────────────────────────

// Preview answers "if I cancel now, what do I get back?" for a booking, without
// changing anything. GET /bookings/:id/refund-preview
func (h *Handler) Preview(c *gin.Context) {
	userID := c.GetString("user_id")
	bookingID := c.Param("id")
	ctx := c.Request.Context()

	var status string
	var checkIn time.Time
	var totalAmount float64
	err := h.svc.db.QueryRow(ctx, `
        SELECT status, check_in_date, total_amount
        FROM bookings WHERE id = $1 AND user_id = $2
    `, bookingID, userID).Scan(&status, &checkIn, &totalAmount)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"success": false, "error": "Booking not found"})
		return
	}

	// Already cancelled — report the refund that exists rather than a quote.
	if status == "cancelled" {
		rec, err := h.svc.GetByBookingID(ctx, bookingID, userID)
		if err == nil {
			c.JSON(http.StatusOK, gin.H{"success": true, "data": gin.H{
				"cancellable": false,
				"reason":      "This booking is already cancelled.",
				"refund":      rec,
			}})
			return
		}
		c.JSON(http.StatusOK, gin.H{"success": true, "data": gin.H{
			"cancellable": false,
			"reason":      "This booking is already cancelled.",
		}})
		return
	}

	if status == "completed" {
		c.JSON(http.StatusOK, gin.H{"success": true, "data": gin.H{
			"cancellable": false,
			"reason":      "This stay is already completed and can no longer be cancelled.",
		}})
		return
	}

	quote, pay, err := h.svc.QuoteBooking(ctx, bookingID, checkIn)
	if err != nil {
		// Log the underlying cause. A bare "Failed to compute refund" hides the
		// most common failure by far: the binary was deployed without running
		// the refund migrations, so payments.refunded_amount does not exist.
		fmt.Printf("refund preview failed for booking %s: %v\n", bookingID, err)
		c.JSON(http.StatusInternalServerError, gin.H{
			"success": false,
			"error":   "Failed to compute refund: " + err.Error(),
		})
		return
	}

	c.JSON(http.StatusOK, gin.H{"success": true, "data": gin.H{
		"cancellable":              true,
		"booking_id":               bookingID,
		"booking_status":           status,
		"paid_online":              pay != nil,
		"total_amount":             totalAmount,
		"amount_paid":              quote.AmountPaid,
		"refund_eligible":          quote.Eligible,
		"refund_amount":            quote.RefundAmount,
		"cancellation_fee":         quote.CancellationFee,
		"refund_percent":           quote.RefundPercent,
		"currency":                 quote.Currency,
		"policy_label":             quote.PolicyLabel,
		"reason":                   quote.Reason,
		"expected_days_min":        quote.ExpectedDaysMin,
		"expected_days_max":        quote.ExpectedDaysMax,
		"expected_completion_date": quote.ExpectedCompletionDate,
		"message":                  quote.Message,
	}})
}

// ─── Guest: reads ─────────────────────────────────────────────────────────────

// MyRefunds lists the signed-in guest's refunds. GET /refunds/my
func (h *Handler) MyRefunds(c *gin.Context) {
	userID := c.GetString("user_id")
	limit, _ := strconv.Atoi(c.Query("limit"))

	list, err := h.svc.List(c.Request.Context(), userID, c.Query("status"), limit)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "error": "Failed to fetch refunds"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": list})
}

// GetRefund returns one refund belonging to the guest. GET /refunds/:id
func (h *Handler) GetRefund(c *gin.Context) {
	userID := c.GetString("user_id")
	rec, err := h.svc.GetByID(c.Request.Context(), c.Param("id"), userID)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"success": false, "error": "Refund not found"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": rec})
}

// GetEvents returns a refund's Requested/Approved/Processed audit trail.
// GET /admin/refunds/:id/events
func (h *Handler) GetEvents(c *gin.Context) {
	events, err := h.svc.GetEvents(c.Request.Context(), c.Param("id"))
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "error": "Failed to load refund events"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": events})
}

// GetBookingRefund returns the refund attached to a booking, if any.
// GET /bookings/:id/refund
func (h *Handler) GetBookingRefund(c *gin.Context) {
	userID := c.GetString("user_id")
	rec, err := h.svc.GetByBookingID(c.Request.Context(), c.Param("id"), userID)
	if err != nil {
		// No refund on this booking is a normal answer, not an error — the
		// app calls this for every cancelled booking, paid online or not.
		if errors.Is(err, pgx.ErrNoRows) {
			c.JSON(http.StatusOK, gin.H{"success": true, "data": nil})
			return
		}
		c.JSON(http.StatusNotFound, gin.H{"success": false, "error": "Refund not found"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": rec})
}

// ─── Admin ────────────────────────────────────────────────────────────────────

// ListAll lists every refund for the admin console. GET /admin/refunds
func (h *Handler) ListAll(c *gin.Context) {
	limit, _ := strconv.Atoi(c.Query("limit"))
	list, err := h.svc.List(c.Request.Context(), "", c.Query("status"), limit)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "error": "Failed to fetch refunds"})
		return
	}

	var totalRefunded float64
	var awaitingApprovalCount int // pending, never submitted — needs an admin decision
	var settlingCount int         // pending, submitted, waiting on the bank
	h.svc.db.QueryRow(c.Request.Context(), `
        SELECT COALESCE(SUM(amount) FILTER (WHERE status = 'processed'), 0),
               COUNT(*) FILTER (WHERE status = 'pending' AND COALESCE(razorpay_refund_id, '') = ''),
               COUNT(*) FILTER (WHERE status = 'pending' AND COALESCE(razorpay_refund_id, '') <> '')
        FROM refunds
    `).Scan(&totalRefunded, &awaitingApprovalCount, &settlingCount)

	c.JSON(http.StatusOK, gin.H{"success": true, "data": list, "summary": gin.H{
		"total_refunded":          totalRefunded,
		"awaiting_approval_count": awaitingApprovalCount,
		"pending_count":           settlingCount,
	}})
}

// Approve sends an as-yet-unsubmitted refund request to Razorpay for the
// first time. POST /admin/refunds/:id/approve
func (h *Handler) Approve(c *gin.Context) {
	ctx := c.Request.Context()
	refundID := c.Param("id")

	rec, err := h.svc.GetByID(ctx, refundID, "")
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"success": false, "error": "Refund not found"})
		return
	}
	if rec.Status != "pending" || rec.RazorpayRefundID != "" {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": "This refund is not awaiting approval"})
		return
	}

	out := h.svc.Submit(ctx, refundID)
	if out.Status == "failed" {
		c.JSON(http.StatusBadGateway, gin.H{"success": false, "error": out.FailureReason, "data": out})
		return
	}

	var userID string
	if err := h.svc.db.QueryRow(ctx, `SELECT user_id FROM refunds WHERE id=$1`, refundID).Scan(&userID); err == nil {
		go h.svc.NotifyInitiated(context.Background(), userID, out)
	}

	c.JSON(http.StatusOK, gin.H{"success": true, "message": "Refund approved and submitted to Razorpay", "data": out})
}

// Reject declines a refund request that has not yet been sent to the
// gateway. POST /admin/refunds/:id/reject
func (h *Handler) Reject(c *gin.Context) {
	ctx := c.Request.Context()
	refundID := c.Param("id")

	var req struct {
		Reason string `json:"reason"`
	}
	_ = c.ShouldBindJSON(&req) // body is optional

	var userID string
	h.svc.db.QueryRow(ctx, `SELECT user_id FROM refunds WHERE id=$1`, refundID).Scan(&userID)

	rec, err := h.svc.Reject(ctx, refundID, req.Reason)
	if err != nil {
		if errors.Is(err, ErrNotAwaitingApproval) {
			c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": "This refund is not awaiting approval"})
			return
		}
		c.JSON(http.StatusNotFound, gin.H{"success": false, "error": "Refund not found"})
		return
	}

	if userID != "" {
		go h.svc.NotifyRejected(context.Background(), userID, rec)
	}

	c.JSON(http.StatusOK, gin.H{"success": true, "message": "Refund request declined", "data": rec})
}

// Retry re-submits a failed refund to the gateway. POST /admin/refunds/:id/retry
func (h *Handler) Retry(c *gin.Context) {
	ctx := c.Request.Context()
	refundID := c.Param("id")

	rec, err := h.svc.GetByID(ctx, refundID, "")
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"success": false, "error": "Refund not found"})
		return
	}
	// A refund that was never submitted goes through Approve instead — Retry
	// is specifically for one that reached the gateway and came back failed.
	// A refund an admin explicitly declined (Reject) also lands on 'failed'
	// but must not be silently resubmitted here.
	if rec.Status != "failed" {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": "Only a failed refund can be retried"})
		return
	}
	if IsAdminDeclined(rec.FailureReason) {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": "This refund request was declined by an admin, not failed by the gateway"})
		return
	}

	// Reopen the row so Submit will pick it up.
	if _, err := h.svc.db.Exec(ctx, `
        UPDATE refunds SET status='pending', failure_reason=NULL, updated_at=NOW() WHERE id=$1
    `, refundID); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "error": "Failed to reopen refund"})
		return
	}

	out := h.svc.Submit(ctx, refundID)
	if out.Status == "failed" {
		c.JSON(http.StatusBadGateway, gin.H{"success": false, "error": out.FailureReason, "data": out})
		return
	}

	var userID string
	if err := h.svc.db.QueryRow(ctx, `SELECT user_id FROM refunds WHERE id=$1`, refundID).Scan(&userID); err == nil {
		go h.svc.NotifyInitiated(context.Background(), userID, out)
	}

	c.JSON(http.StatusOK, gin.H{"success": true, "message": "Refund re-submitted", "data": out})
}

// ─── Razorpay webhook ─────────────────────────────────────────────────────────

type webhookPayload struct {
	Event   string `json:"event"`
	Payload struct {
		Refund struct {
			Entity struct {
				ID     string `json:"id"`
				Status string `json:"status"`
				Notes  struct {
					BookingID string `json:"booking_id"`
				} `json:"notes"`
				ErrorDescription string `json:"error_description"`
			} `json:"entity"`
		} `json:"refund"`
	} `json:"payload"`
}

// Webhook receives refund lifecycle events from Razorpay so a refund that
// settles hours later still reaches "processed" in our database.
// POST /payments/webhook  (public — authenticated by signature)
func (h *Handler) Webhook(c *gin.Context) {
	body, err := io.ReadAll(c.Request.Body)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": "Unable to read body"})
		return
	}

	secret := os.Getenv("RAZORPAY_WEBHOOK_SECRET")
	if secret == "" {
		// Refuse rather than trust an unverified caller with payment state.
		fmt.Println("Webhook rejected: RAZORPAY_WEBHOOK_SECRET is not configured")
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "error": "Webhook not configured"})
		return
	}

	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	expected := hex.EncodeToString(mac.Sum(nil))
	if !hmac.Equal([]byte(expected), []byte(c.GetHeader("X-Razorpay-Signature"))) {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": "Invalid webhook signature"})
		return
	}

	var payload webhookPayload
	if err := json.Unmarshal(body, &payload); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": "Invalid payload"})
		return
	}

	entity := payload.Payload.Refund.Entity
	switch payload.Event {
	case "refund.processed", "refund.failed", "refund.created", "refund.speed_changed":
		if entity.ID == "" {
			break
		}
		status := entity.Status
		if payload.Event == "refund.failed" {
			status = "failed"
		}
		if err := h.svc.MarkFromWebhook(c.Request.Context(), entity.ID, status, entity.ErrorDescription); err != nil {
			fmt.Printf("Webhook %s for %s failed: %v\n", payload.Event, entity.ID, err)
		}
	}

	// Always 200 so Razorpay does not retry events we intentionally ignore.
	c.JSON(http.StatusOK, gin.H{"success": true})
}
