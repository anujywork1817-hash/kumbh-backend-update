package admin

import (
	"context"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/kumbh/capsule-booking/internal/database"
	"github.com/kumbh/capsule-booking/internal/models"
)

// ─── Finance Dashboard (Phase 1) ───────────────────────────────────────────
//
// This is the foundation of the accounting module: Booking → Revenue →
// Customer Payment → Outstanding → Refund, with placeholders for the two
// cards (Operating Expenses, Payment Gateway Charges) that later phases
// will populate from tables that don't exist yet. They report 0 rather
// than being omitted, so the dashboard's 8-card layout is stable across
// phases and nothing on the frontend has to change shape later.

// GetFinanceDashboard godoc
// @Summary Finance dashboard summary
// @Tags admin
// @Security BearerAuth
// @Router /admin/finance/dashboard [get]
func GetFinanceDashboard(c *gin.Context) {
	ctx := context.Background()

	var stats struct {
		TotalBookings         int     `json:"total_bookings"`
		GrossBookingValue     float64 `json:"gross_booking_value"`
		AmountReceived        float64 `json:"amount_received"`
		Outstanding           float64 `json:"outstanding"`
		Refunds               float64 `json:"refunds"`
		OperatingExpenses     float64 `json:"operating_expenses"`
		PaymentGatewayCharges float64 `json:"payment_gateway_charges"`
		NetRevenue            float64 `json:"net_revenue"`
	}

	// Gross Booking Value counts every non-cancelled booking regardless of
	// payment status — it's the value of business booked, not yet netted
	// against what's actually been collected.
	database.Pool.QueryRow(ctx, `
		SELECT COUNT(*), COALESCE(SUM(total_amount), 0)
		FROM bookings WHERE status <> 'cancelled'
	`).Scan(&stats.TotalBookings, &stats.GrossBookingValue)

	// Amount Received is the gross amount ever successfully charged,
	// including payments later (partially) refunded — the refund itself is
	// tracked and subtracted separately below, matching the pipeline:
	// Booking → Revenue → Customer Payment → Outstanding → Refund.
	database.Pool.QueryRow(ctx, `
		SELECT COALESCE(SUM(amount), 0) FROM payments
		WHERE status IN ('success', 'refunded', 'partially_refunded')
	`).Scan(&stats.AmountReceived)

	// Outstanding: confirmed business with no successful payment yet —
	// bookings still sitting in 'pending' (created but never paid).
	database.Pool.QueryRow(ctx, `
		SELECT COALESCE(SUM(total_amount), 0) FROM bookings WHERE status = 'pending'
	`).Scan(&stats.Outstanding)

	database.Pool.QueryRow(ctx, `
		SELECT COALESCE(SUM(amount), 0) FROM refunds WHERE status = 'processed'
	`).Scan(&stats.Refunds)

	// Operating Expenses — Phase 3, now tracked. Payment Gateway Charges
	// remains a Phase 4 placeholder — no gateway-settlement table yet.
	database.Pool.QueryRow(ctx, `
		SELECT COALESCE(SUM(amount + tax), 0) FROM expenses
	`).Scan(&stats.OperatingExpenses)
	stats.PaymentGatewayCharges = 0

	stats.NetRevenue = stats.GrossBookingValue - stats.Refunds -
		stats.OperatingExpenses - stats.PaymentGatewayCharges

	c.JSON(http.StatusOK, models.APIResponse{Success: true, Data: stats})
}

// ─── Revenue Summary (Phase 2) ─────────────────────────────────────────────
//
// Unlike the Finance Dashboard cards above (which report GST-inclusive
// totals — what actually moves through Razorpay), Revenue Summary follows
// the accounting-module spec exactly: GST is a pass-through tax collected
// on the government's behalf, not the business's revenue, so it's reported
// as its own line and excluded from Net Sales. Gross Booking Value here is
// therefore base_amount (pre-tax), not total_amount.

// GetRevenueSummary godoc
// @Summary Revenue summary — Gross Booking Value − Refunds = Net Sales, GST as a separate pass-through line
// @Tags admin
// @Security BearerAuth
// @Router /admin/finance/revenue [get]
func GetRevenueSummary(c *gin.Context) {
	ctx := context.Background()

	var s struct {
		GrossBookingValue     float64 `json:"gross_booking_value"`
		GSTCollected          float64 `json:"gst_collected"`
		Refunds               float64 `json:"refunds"`
		NetSales              float64 `json:"net_sales"`
		CancelledBookings     int     `json:"cancelled_bookings"`
		CancelledBookingValue float64 `json:"cancelled_booking_value"`
	}

	database.Pool.QueryRow(ctx, `
		SELECT COALESCE(SUM(base_amount), 0), COALESCE(SUM(cgst_amount + sgst_amount), 0)
		FROM bookings WHERE status <> 'cancelled'
	`).Scan(&s.GrossBookingValue, &s.GSTCollected)

	database.Pool.QueryRow(ctx, `
		SELECT COALESCE(SUM(amount), 0) FROM refunds WHERE status = 'processed'
	`).Scan(&s.Refunds)

	database.Pool.QueryRow(ctx, `
		SELECT COUNT(*), COALESCE(SUM(total_amount), 0) FROM bookings WHERE status = 'cancelled'
	`).Scan(&s.CancelledBookings, &s.CancelledBookingValue)

	s.NetSales = s.GrossBookingValue - s.Refunds

	c.JSON(http.StatusOK, models.APIResponse{Success: true, Data: s})
}

// GetRevenueReports godoc
// @Summary Revenue grouped by month, country or tent
// @Tags admin
// @Security BearerAuth
// @Router /admin/finance/revenue/reports [get]
func GetRevenueReports(c *gin.Context) {
	ctx := context.Background()
	groupBy := c.DefaultQuery("group_by", "month")

	var groupExpr, joinExpr string
	switch groupBy {
	case "country":
		groupExpr = "u.country"
		joinExpr = "JOIN users u ON u.id = b.user_id"
	case "tent":
		groupExpr = "t.tent_number"
		joinExpr = "JOIN tents t ON t.id = b.tent_id"
	default:
		groupBy = "month"
		groupExpr = "TO_CHAR(b.created_at, 'YYYY-MM')"
	}

	// Refunds are summed per group via a correlated subquery rather than a
	// JOIN, so a booking with more than one refund attempt (a failed retry
	// followed by a successful one) can't double-count its revenue rows.
	rows, err := database.Pool.Query(ctx, `
		SELECT `+groupExpr+` AS group_key,
		       COUNT(*) AS bookings,
		       COALESCE(SUM(b.base_amount), 0) AS base_amount,
		       COALESCE(SUM(b.cgst_amount + b.sgst_amount), 0) AS gst,
		       COALESCE(SUM((
		           SELECT SUM(r.amount) FROM refunds r
		           WHERE r.booking_id = b.id AND r.status = 'processed'
		       )), 0) AS refunds
		FROM bookings b `+joinExpr+`
		WHERE b.status <> 'cancelled'
		GROUP BY group_key
		ORDER BY group_key
	`)
	if err != nil {
		c.JSON(http.StatusInternalServerError, models.APIResponse{Error: "Failed to load revenue report"})
		return
	}
	defer rows.Close()

	report := []gin.H{}
	for rows.Next() {
		var key string
		var bookings int
		var base, gst, refunds float64
		if err := rows.Scan(&key, &bookings, &base, &gst, &refunds); err != nil {
			continue
		}
		report = append(report, gin.H{
			"group":       key,
			"bookings":    bookings,
			"base_amount": base,
			"gst":         gst,
			"refunds":     refunds,
			"net_sales":   base - refunds,
		})
	}

	c.JSON(http.StatusOK, models.APIResponse{Success: true, Data: gin.H{
		"group_by": groupBy,
		"report":   report,
	}})
}

// ─── Customer Payment Tracking (Phase 2) ───────────────────────────────────

// GetPaymentTracking godoc
// @Summary Per-booking payment status — Paid / Partial / Pending / Refunded
// @Tags admin
// @Security BearerAuth
// @Router /admin/finance/payments [get]
func GetPaymentTracking(c *gin.Context) {
	ctx := context.Background()
	page, limit := pageParams(c)
	offset := (page - 1) * limit

	var total int
	database.Pool.QueryRow(ctx, `SELECT COUNT(*) FROM bookings`).Scan(&total)

	rows, err := database.Pool.Query(ctx, `
		SELECT b.id, b.booking_ref, b.status, b.total_amount, b.created_at,
		       u.name, u.email,
		       p.status, p.amount, p.razorpay_payment_id, p.created_at,
		       COALESCE((
		           SELECT SUM(r.amount) FROM refunds r
		           WHERE r.booking_id = b.id AND r.status = 'processed'
		       ), 0)
		FROM bookings b
		JOIN users u ON u.id = b.user_id
		LEFT JOIN LATERAL (
		    SELECT status, amount, razorpay_payment_id, created_at
		    FROM payments WHERE booking_id = b.id
		    ORDER BY created_at DESC LIMIT 1
		) p ON true
		ORDER BY b.created_at DESC
		LIMIT $1 OFFSET $2
	`, limit, offset)
	if err != nil {
		c.JSON(http.StatusInternalServerError, models.APIResponse{Error: "Failed to load payment tracking"})
		return
	}
	defer rows.Close()

	tracking := []gin.H{}
	for rows.Next() {
		var bookingID, bookingRef, bookingStatus, guestName, guestEmail string
		var totalAmount float64
		var createdAt time.Time
		var payStatus *string
		var payAmount *float64
		var payTxnID *string
		var payDate *time.Time
		var refunded float64

		if err := rows.Scan(&bookingID, &bookingRef, &bookingStatus, &totalAmount, &createdAt,
			&guestName, &guestEmail, &payStatus, &payAmount, &payTxnID, &payDate, &refunded); err != nil {
			continue
		}

		received := 0.0
		if payStatus != nil && (*payStatus == "success" || *payStatus == "refunded" || *payStatus == "partially_refunded") {
			received = *payAmount
		}
		pending := totalAmount - received
		if pending < 0 {
			pending = 0
		}

		// Paid/Partial/Pending/Refunded — this system charges the full
		// amount up front via Razorpay (no partial upfront payment), so
		// "Partial" here means partially refunded, not partially paid.
		tag := "Pending"
		switch {
		case refunded > 0 && refunded >= received:
			tag = "Refunded"
		case refunded > 0:
			tag = "Partial"
		case received > 0:
			tag = "Paid"
		}

		tracking = append(tracking, gin.H{
			"booking_id":       bookingID,
			"booking_ref":      bookingRef,
			"guest_name":       guestName,
			"guest_email":      guestEmail,
			"booking_status":   bookingStatus,
			"total_value":      totalAmount,
			"received":         received,
			"pending":          pending,
			"refund_processed": refunded,
			"status_tag":       tag,
			"payment_mode":     "razorpay",
			"transaction_id":   payTxnID,
			"payment_date":     payDate,
			"booked_on":        createdAt,
		})
	}

	c.JSON(http.StatusOK, models.APIResponse{Success: true, Data: gin.H{
		"bookings":   tracking,
		"pagination": paginationMeta(total, page, limit),
	}})
}
