package refund

import (
	"fmt"
	"math"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"
)

// ─── Refund policy ────────────────────────────────────────────────────────────
//
// How much of an online payment a guest gets back depends on how long before
// check-in they cancel. Tiers are configured with REFUND_POLICY_TIERS as a
// comma separated list of "hoursBeforeCheckIn:refundPercent" pairs, e.g.
//
//	REFUND_POLICY_TIERS="168:100,72:75,24:50,0:25"
//
// reads as: cancel 7+ days out → 100% back, 3+ days → 75%, 1+ day → 50%,
// anything later but still before check-in → 25%.
//
// The default is a single "0:100" tier — a full refund any time before
// check-in, no cancellation fee. Set the env var to charge one.
//
// Once check-in has passed nothing is refunded, unless
// REFUND_ALLOW_AFTER_CHECKIN=true, in which case the lowest tier applies.

const defaultTiers = "0:100"

// Tier is one step of the policy: cancelling at least MinHoursBefore hours
// ahead of check-in returns Percent of the amount paid.
type Tier struct {
	MinHoursBefore int
	Percent        float64
}

// Quote is the outcome of applying the policy to a specific booking.
type Quote struct {
	Eligible        bool    `json:"eligible"`
	AmountPaid      float64 `json:"amount_paid"`
	RefundAmount    float64 `json:"refund_amount"`
	CancellationFee float64 `json:"cancellation_fee"`
	RefundPercent   float64 `json:"refund_percent"`
	Currency        string  `json:"currency"`
	PolicyLabel     string  `json:"policy_label"`
	Reason          string  `json:"reason,omitempty"` // why nothing is refundable
	HoursToCheckIn  int     `json:"hours_to_check_in"`

	ExpectedDaysMin        int    `json:"expected_days_min"`
	ExpectedDaysMax        int    `json:"expected_days_max"`
	ExpectedCompletionDate string `json:"expected_completion_date,omitempty"`
	Message                string `json:"message"`
}

// LoadTiers parses REFUND_POLICY_TIERS, falling back to a full-refund policy.
// Tiers come back sorted widest-notice-first so the first match wins.
func LoadTiers() []Tier {
	raw := os.Getenv("REFUND_POLICY_TIERS")
	if strings.TrimSpace(raw) == "" {
		raw = defaultTiers
	}

	var tiers []Tier
	for _, part := range strings.Split(raw, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		bits := strings.SplitN(part, ":", 2)
		if len(bits) != 2 {
			continue
		}
		hours, err1 := strconv.Atoi(strings.TrimSpace(bits[0]))
		pct, err2 := strconv.ParseFloat(strings.TrimSpace(bits[1]), 64)
		if err1 != nil || err2 != nil || hours < 0 {
			continue
		}
		tiers = append(tiers, Tier{MinHoursBefore: hours, Percent: clampPercent(pct)})
	}

	if len(tiers) == 0 {
		tiers = []Tier{{MinHoursBefore: 0, Percent: 100}}
	}
	sort.Slice(tiers, func(i, j int) bool {
		return tiers[i].MinHoursBefore > tiers[j].MinHoursBefore
	})
	return tiers
}

// ExpectedDays returns the settlement window shown to the guest. Defaults to
// the 3–4 working days Razorpay quotes for a normal-speed refund.
func ExpectedDays() (int, int) {
	min := envInt("REFUND_ETA_DAYS_MIN", 3)
	max := envInt("REFUND_ETA_DAYS_MAX", 4)
	if min < 1 {
		min = 1
	}
	if max < min {
		max = min
	}
	return min, max
}

// Speed is the Razorpay refund speed: "normal" settles in a few working days,
// "optimum" attempts an instant reversal where the bank supports it.
func Speed() string {
	s := strings.ToLower(strings.TrimSpace(os.Getenv("REFUND_SPEED")))
	if s != "optimum" {
		return "normal"
	}
	return s
}

// Evaluate applies the policy to a booking that was paid amountPaid, given its
// check-in date. now is passed in so callers and tests share one clock.
func Evaluate(amountPaid float64, checkIn, now time.Time) Quote {
	minDays, maxDays := ExpectedDays()

	q := Quote{
		AmountPaid:      round2(amountPaid),
		Currency:        "INR",
		ExpectedDaysMin: minDays,
		ExpectedDaysMax: maxDays,
	}

	hours := int(math.Floor(checkIn.Sub(now).Hours()))
	q.HoursToCheckIn = hours

	if amountPaid <= 0 {
		q.PolicyLabel = "No online payment on this booking"
		q.Reason = "This booking has no captured online payment, so there is nothing to refund."
		q.Message = "No payment was made for this booking, so no refund is due."
		return q
	}

	tiers := LoadTiers()
	pct := -1.0

	switch {
	case hours >= 0:
		for _, t := range tiers {
			if hours >= t.MinHoursBefore {
				pct = t.Percent
				break
			}
		}
		if pct < 0 {
			// No tier reaches down this far — nothing refundable this late.
			pct = 0
		}
	case allowAfterCheckIn():
		pct = tiers[len(tiers)-1].Percent
	default:
		pct = 0
		q.Reason = "Check-in has already started, so this booking is no longer refundable."
	}

	q.RefundPercent = pct
	q.RefundAmount = round2(amountPaid * pct / 100)
	q.CancellationFee = round2(amountPaid - q.RefundAmount)
	q.PolicyLabel = labelFor(pct, hours)
	q.Eligible = q.RefundAmount > 0

	if !q.Eligible {
		if q.Reason == "" {
			q.Reason = "Cancelling this close to check-in is non-refundable under our cancellation policy."
		}
		q.Message = "This booking can be cancelled, but no amount is refundable under our cancellation policy."
		return q
	}

	completion := AddWorkingDays(now, maxDays)
	q.ExpectedCompletionDate = completion.Format("02 Jan 2006")
	q.Message = fmt.Sprintf(
		"₹%.2f will be refunded to your original payment method. You will receive the money within %d to %d working days.",
		q.RefundAmount, minDays, maxDays,
	)
	return q
}

func labelFor(pct float64, hours int) string {
	switch {
	case pct >= 100:
		return "Free cancellation — full refund"
	case pct <= 0 && hours < 0:
		return "Non-refundable — check-in has passed"
	case pct <= 0:
		return "Non-refundable — cancelled too close to check-in"
	default:
		return fmt.Sprintf("Partial refund — %.0f%% of the amount paid", pct)
	}
}

// AddWorkingDays advances from by n days, skipping Saturdays and Sundays.
func AddWorkingDays(from time.Time, n int) time.Time {
	d := from
	for added := 0; added < n; {
		d = d.AddDate(0, 0, 1)
		if d.Weekday() != time.Saturday && d.Weekday() != time.Sunday {
			added++
		}
	}
	return d
}

func allowAfterCheckIn() bool {
	return strings.EqualFold(strings.TrimSpace(os.Getenv("REFUND_ALLOW_AFTER_CHECKIN")), "true")
}

func clampPercent(p float64) float64 {
	if p < 0 {
		return 0
	}
	if p > 100 {
		return 100
	}
	return p
}

func round2(v float64) float64 {
	return math.Round(v*100) / 100
}

func envInt(key string, fallback int) int {
	if v := os.Getenv(key); v != "" {
		if i, err := strconv.Atoi(v); err == nil {
			return i
		}
	}
	return fallback
}
