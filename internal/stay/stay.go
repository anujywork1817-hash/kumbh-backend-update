package stay

import "time"

// Fixed stay timings, IST: check-in 11:00 AM, check-out 11:00 AM.
const (
	CheckInHour   = 11
	CheckOutHour  = 11
	CheckInClock  = "11:00"
	CheckOutClock = "11:00"
	CheckInLabel  = "11:00 AM"
	CheckOutLabel = "11:00 AM"
)

// FixedZone so it works in Docker/EB without tzdata.
var IST = time.FixedZone("IST", 5*60*60+30*60)

// CheckInAt turns a DATE (scanned as UTC midnight) into 11:00 IST that day.
func CheckInAt(d time.Time) time.Time {
	return time.Date(d.Year(), d.Month(), d.Day(), CheckInHour, 0, 0, 0, IST)
}

// CheckOutAt turns a DATE into 11:00 IST that day.
func CheckOutAt(d time.Time) time.Time {
	return time.Date(d.Year(), d.Month(), d.Day(), CheckOutHour, 0, 0, 0, IST)
}
