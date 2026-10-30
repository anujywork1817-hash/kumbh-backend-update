package refund

import (
"testing"
"time"
)

func TestCheckInAtIs11AMIST(t *testing.T) {
d := time.Date(2026, 11, 10, 0, 0, 0, 0, time.UTC) // a DATE scanned from Postgres
got := CheckInAt(d)
if got.Hour() != 11 || got.UTC().Hour() != 5 || got.UTC().Minute() != 30 {
t.Fatalf("expected 11:00 IST (05:30 UTC), got %v", got)
}
// Cancelling 24h before 11:00 IST must count as exactly 24 hours.
q := Evaluate(1000, got, got.Add(-24*time.Hour))
if q.HoursToCheckIn != 24 {
t.Fatalf("expected 24 hours, got %d", q.HoursToCheckIn)
}
}