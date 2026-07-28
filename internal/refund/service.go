package refund

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/kumbh/capsule-booking/internal/mailer"
	"github.com/kumbh/capsule-booking/internal/notify"
	razorpay "github.com/razorpay/razorpay-go"
)

// ErrAlreadyRefunded is returned when a live refund already exists for a booking.
var ErrAlreadyRefunded = errors.New("a refund has already been initiated for this booking")

// Service owns the refund lifecycle: quoting, recording, calling Razorpay, and
// keeping payment/refund rows in step.
type Service struct {
	db     *pgxpool.Pool
	mailer *mailer.Mailer
}

func NewService(db *pgxpool.Pool, m *mailer.Mailer) *Service {
	return &Service{db: db, mailer: m}
}

// PaidPayment is the captured online payment backing a booking.
type PaidPayment struct {
	ID                string
	RazorpayPaymentID string
	Amount            float64
	RefundedAmount    float64
	Currency          string
}

// Record is a refund row as stored and as returned to clients.
type Record struct {
	ID                     string  `json:"id"`
	BookingID              string  `json:"booking_id"`
	BookingRef             string  `json:"booking_ref,omitempty"`
	RazorpayRefundID       string  `json:"razorpay_refund_id,omitempty"`
	RazorpayPaymentID      string  `json:"razorpay_payment_id,omitempty"`
	Amount                 float64 `json:"amount"`
	OriginalAmount         float64 `json:"original_amount"`
	CancellationFee        float64 `json:"cancellation_fee"`
	RefundPercent          float64 `json:"refund_percent"`
	Currency               string  `json:"currency"`
	Status                 string  `json:"status"`
	Speed                  string  `json:"speed"`
	PolicyLabel            string  `json:"policy_label,omitempty"`
	Reason                 string  `json:"reason,omitempty"`
	FailureReason          string  `json:"failure_reason,omitempty"`
	ExpectedDaysMin        int     `json:"expected_days_min"`
	ExpectedDaysMax        int     `json:"expected_days_max"`
	ExpectedCompletionDate string  `json:"expected_completion_date,omitempty"`
	Message                string  `json:"message"`
	CreatedAt              string  `json:"created_at"`
	ProcessedAt            string  `json:"processed_at,omitempty"`
}

// ─── Lookups ──────────────────────────────────────────────────────────────────

// FindPaidPayment returns the successful (or part-refunded) payment for a
// booking. It returns nil, nil when the booking was never paid online.
func (s *Service) FindPaidPayment(ctx context.Context, q pgx.Tx, bookingID string) (*PaidPayment, error) {
	const sql = `
        SELECT id, COALESCE(razorpay_payment_id, ''), amount,
               COALESCE(refunded_amount, 0), COALESCE(currency, 'INR')
        FROM payments
        WHERE booking_id = $1
          AND status IN ('success', 'partially_refunded')
          AND razorpay_payment_id IS NOT NULL
          AND razorpay_payment_id <> ''
        ORDER BY created_at DESC
        LIMIT 1`

	var p PaidPayment
	var err error
	if q != nil {
		err = q.QueryRow(ctx, sql, bookingID).Scan(&p.ID, &p.RazorpayPaymentID, &p.Amount, &p.RefundedAmount, &p.Currency)
	} else {
		err = s.db.QueryRow(ctx, sql, bookingID).Scan(&p.ID, &p.RazorpayPaymentID, &p.Amount, &p.RefundedAmount, &p.Currency)
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &p, nil
}

// QuoteBooking builds a refund quote for a booking without changing anything.
func (s *Service) QuoteBooking(ctx context.Context, bookingID string, checkIn time.Time) (Quote, *PaidPayment, error) {
	pay, err := s.FindPaidPayment(ctx, nil, bookingID)
	if err != nil {
		return Quote{}, nil, err
	}
	paid := 0.0
	if pay != nil {
		// Only the not-yet-returned part of the payment can be refunded again.
		paid = pay.Amount - pay.RefundedAmount
		if paid < 0 {
			paid = 0
		}
	}
	return Evaluate(paid, checkIn, time.Now()), pay, nil
}

// ─── Recording ────────────────────────────────────────────────────────────────

// CreatePending writes a pending refund row inside the caller's transaction.
// The unique index on (booking_id) where status <> 'failed' makes a duplicate
// cancellation surface as ErrAlreadyRefunded rather than a second reversal.
func (s *Service) CreatePending(ctx context.Context, tx pgx.Tx, userID, bookingID string, pay *PaidPayment, q Quote, reason string) (string, error) {
	id := uuid.New().String()
	completion := AddWorkingDays(time.Now(), q.ExpectedDaysMax)

	_, err := tx.Exec(ctx, `
        INSERT INTO refunds (
            id, booking_id, payment_id, user_id, razorpay_payment_id,
            amount, original_amount, cancellation_fee, refund_percent, currency,
            status, speed, policy_label, reason,
            expected_days_min, expected_days_max, expected_completion_date,
            created_at, updated_at
        ) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,'pending',$11,$12,$13,$14,$15,$16,NOW(),NOW())
    `, id, bookingID, pay.ID, userID, pay.RazorpayPaymentID,
		q.RefundAmount, q.AmountPaid, q.CancellationFee, q.RefundPercent, q.Currency,
		Speed(), q.PolicyLabel, reason,
		q.ExpectedDaysMin, q.ExpectedDaysMax, completion,
	)
	if err != nil {
		if isUniqueViolation(err) {
			return "", ErrAlreadyRefunded
		}
		return "", err
	}
	return id, nil
}

// ─── Gateway ──────────────────────────────────────────────────────────────────

func newRazorpayClient() *razorpay.Client {
	return razorpay.NewClient(
		os.Getenv("RAZORPAY_KEY_ID"),
		os.Getenv("RAZORPAY_KEY_SECRET"),
	)
}

// Submit sends a recorded pending refund to Razorpay and reconciles the result.
// It never returns an error for a gateway rejection — the refund row is marked
// failed and the caller decides what to tell the guest.
func (s *Service) Submit(ctx context.Context, refundID string) Record {
	rec, err := s.GetByID(ctx, refundID, "")
	if err != nil {
		return Record{ID: refundID, Status: "failed", FailureReason: "Refund record not found"}
	}
	if rec.Status != "pending" || rec.RazorpayRefundID != "" {
		return rec // already submitted
	}

	client := newRazorpayClient()
	amountPaise := int(rec.Amount*100 + 0.5)

	body, err := client.Payment.Refund(rec.RazorpayPaymentID, amountPaise, map[string]interface{}{
		"speed": rec.Speed,
		"notes": map[string]interface{}{
			"booking_id":  rec.BookingID,
			"booking_ref": rec.BookingRef,
			"refund_id":   rec.ID,
			"reason":      "Guest cancelled the booking",
		},
	}, nil)

	if err != nil {
		msg := gatewayMessage(err)
		s.db.Exec(ctx, `
            UPDATE refunds SET status='failed', failure_reason=$1, updated_at=NOW()
            WHERE id=$2`, msg, rec.ID)
		fmt.Printf("Refund failed for booking %s: %v\n", rec.BookingID, err)
		rec.Status = "failed"
		rec.FailureReason = msg
		rec.Message = "We could not reach the payment gateway. Our team has been notified and will " +
			"complete your refund manually within " + fmt.Sprint(rec.ExpectedDaysMax) + " working days."
		return rec
	}

	gatewayRefundID := stringOf(body["id"])
	gatewayStatus := normalizeStatus(stringOf(body["status"]))

	var processedAt interface{}
	if gatewayStatus == "processed" {
		processedAt = time.Now()
	}

	if _, err := s.db.Exec(ctx, `
        UPDATE refunds
        SET razorpay_refund_id=$1, status=$2, processed_at=$3, updated_at=NOW()
        WHERE id=$4
    `, gatewayRefundID, gatewayStatus, processedAt, rec.ID); err != nil {
		fmt.Printf("Refund %s accepted by gateway but DB update failed: %v\n", gatewayRefundID, err)
	}

	s.applyToPayment(ctx, rec.RazorpayPaymentID, rec.Amount)

	rec.RazorpayRefundID = gatewayRefundID
	rec.Status = gatewayStatus
	rec.Message = refundMessage(rec)
	return rec
}

// applyToPayment moves the reversed payment row to refunded /
// partially_refunded and accumulates how much has been returned. It is scoped
// to the exact gateway payment so other payment attempts on the same booking
// (abandoned orders, retries) are left untouched.
func (s *Service) applyToPayment(ctx context.Context, razorpayPaymentID string, amount float64) {
	_, err := s.db.Exec(ctx, `
        UPDATE payments
        SET refunded_amount = COALESCE(refunded_amount, 0) + $2,
            status = CASE
                WHEN COALESCE(refunded_amount, 0) + $2 >= amount THEN 'refunded'
                ELSE 'partially_refunded'
            END,
            updated_at = NOW()
        WHERE razorpay_payment_id = $1
          AND status IN ('success', 'partially_refunded')
    `, razorpayPaymentID, amount)
	if err != nil {
		fmt.Printf("Failed to mark payment %s refunded: %v\n", razorpayPaymentID, err)
	}
}

// ─── Reads ────────────────────────────────────────────────────────────────────

const selectRefund = `
    SELECT r.id, r.booking_id, COALESCE(b.booking_ref, ''),
           COALESCE(r.razorpay_refund_id, ''), r.razorpay_payment_id,
           r.amount, r.original_amount, r.cancellation_fee, r.refund_percent, r.currency,
           r.status, r.speed, COALESCE(r.policy_label, ''), COALESCE(r.reason, ''),
           COALESCE(r.failure_reason, ''),
           r.expected_days_min, r.expected_days_max, r.expected_completion_date,
           r.created_at, r.processed_at
    FROM refunds r
    LEFT JOIN bookings b ON b.id = r.booking_id`

func scanRefund(row pgx.Row) (Record, error) {
	var r Record
	var expected, processed *time.Time
	var created time.Time

	err := row.Scan(&r.ID, &r.BookingID, &r.BookingRef,
		&r.RazorpayRefundID, &r.RazorpayPaymentID,
		&r.Amount, &r.OriginalAmount, &r.CancellationFee, &r.RefundPercent, &r.Currency,
		&r.Status, &r.Speed, &r.PolicyLabel, &r.Reason, &r.FailureReason,
		&r.ExpectedDaysMin, &r.ExpectedDaysMax, &expected,
		&created, &processed)
	if err != nil {
		return r, err
	}

	r.CreatedAt = created.Format(time.RFC3339)
	if expected != nil {
		r.ExpectedCompletionDate = expected.Format("02 Jan 2006")
	}
	if processed != nil {
		r.ProcessedAt = processed.Format(time.RFC3339)
	}
	r.Message = refundMessage(r)
	return r, nil
}

// GetByID loads a refund. When userID is non-empty the row must belong to them.
func (s *Service) GetByID(ctx context.Context, refundID, userID string) (Record, error) {
	sql := selectRefund + ` WHERE r.id = $1`
	args := []interface{}{refundID}
	if userID != "" {
		sql += ` AND r.user_id = $2`
		args = append(args, userID)
	}
	return scanRefund(s.db.QueryRow(ctx, sql, args...))
}

// GetByBookingID loads the live refund attached to a booking, if any.
func (s *Service) GetByBookingID(ctx context.Context, bookingID, userID string) (Record, error) {
	sql := selectRefund + ` WHERE r.booking_id = $1`
	args := []interface{}{bookingID}
	if userID != "" {
		sql += ` AND r.user_id = $2`
		args = append(args, userID)
	}
	sql += ` ORDER BY (r.status <> 'failed') DESC, r.created_at DESC LIMIT 1`
	return scanRefund(s.db.QueryRow(ctx, sql, args...))
}

// List returns refunds, newest first. Empty userID lists every user's refunds.
func (s *Service) List(ctx context.Context, userID, status string, limit int) ([]Record, error) {
	sql := selectRefund + ` WHERE 1=1`
	args := []interface{}{}
	if userID != "" {
		args = append(args, userID)
		sql += fmt.Sprintf(" AND r.user_id = $%d", len(args))
	}
	if status != "" {
		args = append(args, status)
		sql += fmt.Sprintf(" AND r.status = $%d", len(args))
	}
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	args = append(args, limit)
	sql += fmt.Sprintf(" ORDER BY r.created_at DESC LIMIT $%d", len(args))

	rows, err := s.db.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []Record{}
	for rows.Next() {
		r, err := scanRefund(rows)
		if err != nil {
			continue
		}
		out = append(out, r)
	}
	return out, nil
}

// MarkFromWebhook reconciles a gateway-pushed refund status change.
func (s *Service) MarkFromWebhook(ctx context.Context, gatewayRefundID, status, failureReason string) error {
	status = normalizeStatus(status)

	var processedAt interface{}
	if status == "processed" {
		processedAt = time.Now()
	}

	tag, err := s.db.Exec(ctx, `
        UPDATE refunds
        SET status = $1,
            processed_at = COALESCE(processed_at, $2),
            failure_reason = CASE WHEN $3 <> '' THEN $3 ELSE failure_reason END,
            updated_at = NOW()
        WHERE razorpay_refund_id = $4 AND status <> $1
    `, status, processedAt, failureReason, gatewayRefundID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return nil // unknown or unchanged — nothing to do
	}

	if status == "processed" {
		go s.notifyProcessed(context.Background(), gatewayRefundID)
	}
	return nil
}

// ─── Guest messaging ──────────────────────────────────────────────────────────

func refundMessage(r Record) string {
	switch r.Status {
	case "processed":
		return fmt.Sprintf("₹%.2f has been refunded to your original payment method.", r.Amount)
	case "failed":
		return "Your refund could not be processed automatically. Our support team is on it and " +
			"will complete it manually."
	default:
		return fmt.Sprintf(
			"₹%.2f is on its way back to your original payment method. You will receive the money within %d to %d working days.",
			r.Amount, r.ExpectedDaysMin, r.ExpectedDaysMax,
		)
	}
}

// NotifyInitiated saves an in-app notification and emails the guest that the
// refund is on its way. Safe to call in a goroutine.
func (s *Service) NotifyInitiated(ctx context.Context, userID string, rec Record) {
	notify.SendToUser(s.db, userID,
		"Refund Initiated 💸",
		fmt.Sprintf("₹%.2f for booking %s will reach your account within %d–%d working days.",
			rec.Amount, rec.BookingRef, rec.ExpectedDaysMin, rec.ExpectedDaysMax),
		"refund",
	)

	if s.mailer == nil {
		return
	}
	data, err := s.emailData(ctx, rec)
	if err != nil {
		fmt.Printf("Refund email skipped: %v\n", err)
		return
	}
	if err := s.mailer.SendRefundInitiated(data.Email, data.Payload); err != nil {
		fmt.Printf("Refund email failed for %s: %v\n", data.Email, err)
	}
}

func (s *Service) notifyProcessed(ctx context.Context, gatewayRefundID string) {
	rec, err := scanRefund(s.db.QueryRow(ctx, selectRefund+` WHERE r.razorpay_refund_id = $1`, gatewayRefundID))
	if err != nil {
		return
	}

	var userID string
	if err := s.db.QueryRow(ctx, `SELECT user_id FROM refunds WHERE id = $1`, rec.ID).Scan(&userID); err == nil {
		notify.SendToUser(s.db, userID,
			"Refund Completed ✅",
			fmt.Sprintf("₹%.2f for booking %s has been credited to your original payment method.",
				rec.Amount, rec.BookingRef),
			"refund",
		)
	}

	if s.mailer == nil {
		return
	}
	data, err := s.emailData(ctx, rec)
	if err != nil {
		return
	}
	if err := s.mailer.SendRefundCompleted(data.Email, data.Payload); err != nil {
		fmt.Printf("Refund completed email failed for %s: %v\n", data.Email, err)
	}
}

type refundEmail struct {
	Email   string
	Payload mailer.RefundEmailData
}

func (s *Service) emailData(ctx context.Context, rec Record) (refundEmail, error) {
	var name, email, tentNumber string
	err := s.db.QueryRow(ctx, `
        SELECT u.name, u.email, COALESCE(t.tent_number, '')
        FROM refunds r
        JOIN users u ON u.id = r.user_id
        LEFT JOIN bookings b ON b.id = r.booking_id
        LEFT JOIN tents t ON t.id = b.tent_id
        WHERE r.id = $1
    `, rec.ID).Scan(&name, &email, &tentNumber)
	if err != nil {
		return refundEmail{}, err
	}
	if email == "" {
		return refundEmail{}, errors.New("guest has no email on file")
	}

	return refundEmail{
		Email: email,
		Payload: mailer.RefundEmailData{
			GuestName:          name,
			BookingRef:         rec.BookingRef,
			TentName:           tentNumber,
			RefundAmount:       rec.Amount,
			AmountPaid:         rec.OriginalAmount,
			CancellationFee:    rec.CancellationFee,
			RefundID:           firstNonEmpty(rec.RazorpayRefundID, rec.ID),
			PolicyLabel:        rec.PolicyLabel,
			ExpectedDaysMin:    rec.ExpectedDaysMin,
			ExpectedDaysMax:    rec.ExpectedDaysMax,
			ExpectedDate:       rec.ExpectedCompletionDate,
			InitiatedOn:        time.Now().Format("02 Jan 2006, 3:04 PM"),
			HasCancellationFee: rec.CancellationFee > 0,
		},
	}, nil
}

// ─── helpers ──────────────────────────────────────────────────────────────────

func normalizeStatus(s string) string {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "processed":
		return "processed"
	case "failed":
		return "failed"
	default:
		return "pending"
	}
}

func stringOf(v interface{}) string {
	if v == nil {
		return ""
	}
	return fmt.Sprintf("%v", v)
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}

func gatewayMessage(err error) string {
	msg := err.Error()
	if len(msg) > 400 {
		msg = msg[:400]
	}
	return msg
}

func isUniqueViolation(err error) bool {
	return strings.Contains(err.Error(), "23505") ||
		strings.Contains(strings.ToLower(err.Error()), "duplicate key")
}
