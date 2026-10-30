package mailer

// BookingEmailData is used in booking_confirmation.html
type BookingEmailData struct {
	GuestName  string
	BookingRef string
	TentName   string
	TentType   string
	CheckIn    string
	CheckOut   string
	Nights     int
	// See PaymentEmailData for the GST fields — same split, same rule.
	BaseAmount  float64
	CGSTAmount  float64
	SGSTAmount  float64
	GSTRate     float64
	TotalAmount float64
	BookingDate string
}

// GuestInfo is one additional guest beyond whoever booked — shown in the
// confirmation email (and the WhatsApp equivalent, whatsapp.GuestInfo) so
// the party's full guest list is on record, not just the payer.
type GuestInfo struct {
	Name  string
	Phone string
}

// PaymentEmailData is used in payment_success.html
type PaymentEmailData struct {
	GuestName  string
	BookingRef string
	TentName   string
	TentType   string
	CheckIn    string
	CheckOut   string
	Nights     int
	Guests     int
	// BaseAmount is the room charge before tax; CGSTAmount/SGSTAmount split
	// GST evenly per India's hotel-accommodation rule (12% under ₹7,500/night,
	// 18% at or above); AmountPaid is base + cgst + sgst, the actual charge.
	BaseAmount  float64
	CGSTAmount  float64
	SGSTAmount  float64
	GSTRate     float64
	AmountPaid  float64
	PaymentID   string
	PaymentDate string
	// QRDataURI is a base64 "data:image/png;base64,..." string (see
	// mailer.QRDataURI) — empty when the booking has no QR token yet, in
	// which case the template hides the QR block entirely rather than
	// showing a broken image.
	QRDataURI string
	// AdditionalGuests is empty for a solo booking, in which case the
	// template hides the "Other Guests" section entirely.
	AdditionalGuests []GuestInfo
	SupportEmail     string
	SupportPhone     string
}

// CancellationEmailData is used in cancellation.html
type CancellationEmailData struct {
	GuestName  string
	BookingRef string
	TentName   string
	CheckIn    string
	CheckOut   string
}

// RefundEmailData is used in refund_initiated.html and refund_completed.html
type RefundEmailData struct {
	GuestName          string
	BookingRef         string
	TentName           string
	RefundAmount       float64
	AmountPaid         float64
	CancellationFee    float64
	RefundID           string
	PolicyLabel        string
	ExpectedDaysMin    int
	ExpectedDaysMax    int
	ExpectedDate       string
	InitiatedOn        string
	HasCancellationFee bool
}

// PasswordResetEmailData is used in password_reset.html
type PasswordResetEmailData struct {
	GuestName string
	Code      string
}

// EmailVerificationData is used in email_verification.html
type EmailVerificationData struct {
	GuestName string
	Code      string
}

// CheckinReminderEmailData is used in checkin_reminder.html
type CheckinReminderEmailData struct {
	Heading     string
	Body        string
	CheckInTime string
}
