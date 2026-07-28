package mailer

// BookingEmailData is used in booking_confirmation.html
type BookingEmailData struct {
	GuestName   string
	BookingRef  string
	TentName    string
	TentType    string
	CheckIn     string
	CheckOut    string
	Nights      int
	TotalAmount float64
	BookingDate string
}

// PaymentEmailData is used in payment_success.html
type PaymentEmailData struct {
	GuestName   string
	BookingRef  string
	TentName    string
	CheckIn     string
	CheckOut    string
	AmountPaid  float64
	PaymentID   string
	PaymentDate string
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
	ResetURL  string
}
