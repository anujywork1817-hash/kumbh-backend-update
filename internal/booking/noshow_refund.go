package booking

import (
	"context"
	"fmt"
	"math"
	"os"
	"strconv"

	"github.com/kumbh/capsule-booking/internal/refund"
)

// NOSHOW_REFUND_PERCENT: 0 (default) = a paid no-show forfeits the payment.
// Anything above 0 raises a PENDING refund for that share, which an admin
// still approves from the console like any other refund.
func noShowRefundPercent() float64 {
	v, err := strconv.ParseFloat(os.Getenv("NOSHOW_REFUND_PERCENT"), 64)
	if err != nil || v < 0 {
		return 0
	}
	if v > 100 {
		return 100
	}
	return v
}

func (h *Handler) raiseNoShowRefund(ctx context.Context, ref string) {
	pct := noShowRefundPercent()
	if pct <= 0 {
		return
	}
	var id, userID string
	if err := h.db.QueryRow(ctx,
		`SELECT id::text, user_id::text FROM bookings WHERE booking_ref=$1`, ref).Scan(&id, &userID); err != nil {
		return
	}
	tx, err := h.db.Begin(ctx)
	if err != nil {
		return
	}
	defer tx.Rollback(ctx)

	pay, err := h.refunds.FindPaidPayment(ctx, tx, id)
	if err != nil || pay == nil {
		return // not paid online: nothing to refund
	}
	paid := pay.Amount - pay.RefundedAmount
	if paid <= 0 {
		return
	}
	amt := math.Round(paid*pct) / 100
	minD, maxD := refund.ExpectedDays()
	q := refund.Quote{
		Eligible:        amt > 0,
		AmountPaid:      paid,
		RefundAmount:    amt,
		CancellationFee: paid - amt,
		RefundPercent:   pct,
		Currency:        "INR",
		PolicyLabel:     fmt.Sprintf("No-show - %.0f%% of the amount paid", pct),
		ExpectedDaysMin: minD,
		ExpectedDaysMax: maxD,
	}
	if _, err := h.refunds.CreatePending(ctx, tx, userID, id, pay, q, "No-show cancellation"); err != nil {
		fmt.Printf("No-show refund for %s not recorded: %v\n", ref, err)
		return
	}
	if err := tx.Commit(ctx); err == nil {
		fmt.Printf("No-show refund raised for %s (%.0f%%, pending approval)\n", ref, pct)
	}
}
