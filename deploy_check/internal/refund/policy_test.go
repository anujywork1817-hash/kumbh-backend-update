package refund

import (
	"testing"
	"time"
)

func TestEvaluateFullRefundByDefault(t *testing.T) {
	t.Setenv("REFUND_POLICY_TIERS", "")

	now := time.Date(2026, 7, 26, 10, 0, 0, 0, time.UTC)
	checkIn := now.AddDate(0, 0, 10)

	q := Evaluate(5000, checkIn, now)

	if !q.Eligible {
		t.Fatalf("expected eligible refund, got %+v", q)
	}
	if q.RefundAmount != 5000 {
		t.Errorf("RefundAmount = %v, want 5000", q.RefundAmount)
	}
	if q.CancellationFee != 0 {
		t.Errorf("CancellationFee = %v, want 0", q.CancellationFee)
	}
	if q.ExpectedDaysMin != 3 || q.ExpectedDaysMax != 4 {
		t.Errorf("ETA = %d-%d, want 3-4", q.ExpectedDaysMin, q.ExpectedDaysMax)
	}
}

func TestEvaluateTiers(t *testing.T) {
	t.Setenv("REFUND_POLICY_TIERS", "168:100,72:75,24:50,0:25")
	now := time.Date(2026, 7, 26, 10, 0, 0, 0, time.UTC)

	cases := []struct {
		name       string
		hoursAhead int
		wantAmount float64
		wantFee    float64
	}{
		{"8 days out - full", 24 * 8, 1000, 0},
		{"exactly 7 days - full", 168, 1000, 0},
		{"4 days out - 75%", 24 * 4, 750, 250},
		{"2 days out - 50%", 48, 500, 500},
		{"6 hours out - 25%", 6, 250, 750},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			checkIn := now.Add(time.Duration(tc.hoursAhead) * time.Hour)
			q := Evaluate(1000, checkIn, now)

			if q.RefundAmount != tc.wantAmount {
				t.Errorf("RefundAmount = %v, want %v", q.RefundAmount, tc.wantAmount)
			}
			if q.CancellationFee != tc.wantFee {
				t.Errorf("CancellationFee = %v, want %v", q.CancellationFee, tc.wantFee)
			}
			// The two parts must always add back up to what was paid.
			if got := q.RefundAmount + q.CancellationFee; got != 1000 {
				t.Errorf("refund + fee = %v, want 1000", got)
			}
		})
	}
}

func TestEvaluateAfterCheckInIsNonRefundable(t *testing.T) {
	t.Setenv("REFUND_POLICY_TIERS", "0:100")
	t.Setenv("REFUND_ALLOW_AFTER_CHECKIN", "false")

	now := time.Date(2026, 7, 26, 10, 0, 0, 0, time.UTC)
	checkIn := now.Add(-2 * time.Hour) // stay already started

	q := Evaluate(3000, checkIn, now)

	if q.Eligible {
		t.Errorf("expected non-refundable after check-in, got %+v", q)
	}
	if q.RefundAmount != 0 {
		t.Errorf("RefundAmount = %v, want 0", q.RefundAmount)
	}
	if q.CancellationFee != 3000 {
		t.Errorf("CancellationFee = %v, want 3000", q.CancellationFee)
	}
}

func TestEvaluateNoPaymentMeansNoRefund(t *testing.T) {
	now := time.Date(2026, 7, 26, 10, 0, 0, 0, time.UTC)

	q := Evaluate(0, now.AddDate(0, 0, 5), now)

	if q.Eligible {
		t.Errorf("expected no refund without payment, got %+v", q)
	}
	if q.RefundAmount != 0 {
		t.Errorf("RefundAmount = %v, want 0", q.RefundAmount)
	}
}

func TestEvaluateRoundsToPaise(t *testing.T) {
	t.Setenv("REFUND_POLICY_TIERS", "0:33")
	now := time.Date(2026, 7, 26, 10, 0, 0, 0, time.UTC)

	q := Evaluate(1000, now.AddDate(0, 0, 3), now)

	if q.RefundAmount != 330 {
		t.Errorf("RefundAmount = %v, want 330", q.RefundAmount)
	}
	if q.RefundAmount+q.CancellationFee != 1000 {
		t.Errorf("parts do not reconcile: %v + %v", q.RefundAmount, q.CancellationFee)
	}
}

func TestAddWorkingDaysSkipsWeekend(t *testing.T) {
	// Thursday 30 Jul 2026 + 4 working days -> Wednesday 5 Aug 2026
	thursday := time.Date(2026, 7, 30, 12, 0, 0, 0, time.UTC)

	got := AddWorkingDays(thursday, 4)

	want := time.Date(2026, 8, 5, 12, 0, 0, 0, time.UTC)
	if !got.Equal(want) {
		t.Errorf("AddWorkingDays = %v, want %v", got.Format("2006-01-02"), want.Format("2006-01-02"))
	}
	if got.Weekday() == time.Saturday || got.Weekday() == time.Sunday {
		t.Errorf("landed on a weekend: %v", got.Weekday())
	}
}

func TestLoadTiersSortsWidestNoticeFirst(t *testing.T) {
	t.Setenv("REFUND_POLICY_TIERS", "24:50,168:100,72:75")

	tiers := LoadTiers()

	if len(tiers) != 3 {
		t.Fatalf("got %d tiers, want 3", len(tiers))
	}
	if tiers[0].MinHoursBefore != 168 || tiers[2].MinHoursBefore != 24 {
		t.Errorf("tiers not sorted descending: %+v", tiers)
	}
}

func TestLoadTiersFallsBackOnGarbage(t *testing.T) {
	t.Setenv("REFUND_POLICY_TIERS", "not-a-tier,,xx:yy")

	tiers := LoadTiers()

	if len(tiers) != 1 || tiers[0].Percent != 100 {
		t.Errorf("expected full-refund fallback, got %+v", tiers)
	}
}
