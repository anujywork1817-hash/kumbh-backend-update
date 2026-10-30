package refund

import (
	"time"

	"github.com/kumbh/capsule-booking/internal/stay"
)

// CheckInAt turns a check-in DATE into the real check-in moment (11:00 IST).
func CheckInAt(d time.Time) time.Time { return stay.CheckInAt(d) }
