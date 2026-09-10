package mailer

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"html/template"
	"net/smtp"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

type Mailer struct {
	host     string
	port     int
	username string
	password string
	from     string
}

// domainFromAddr pulls the host out of a "Name <user@host>" or bare
// "user@host" From value, for building a Message-ID that matches the sender.
func domainFromAddr(from string) string {
	s := from
	if i := strings.LastIndex(s, "<"); i != -1 {
		s = s[i+1:]
	}
	s = strings.TrimSuffix(strings.TrimSpace(s), ">")
	if at := strings.LastIndex(s, "@"); at != -1 {
		return s[at+1:]
	}
	return "localhost"
}

func New() *Mailer {
	port, _ := strconv.Atoi(os.Getenv("SMTP_PORT"))
	return &Mailer{
		host:     os.Getenv("SMTP_HOST"),
		port:     port,
		username: os.Getenv("SMTP_USER"),
		password: os.Getenv("SMTP_PASS"),
		from:     os.Getenv("SMTP_FROM"),
	}
}

func (m *Mailer) Send(to, subject, tmplName string, data interface{}) error {
	// Support both relative and absolute template paths
	tmplPath := filepath.Join("internal", "mailer", "templates", tmplName)
	if _, err := os.Stat(tmplPath); os.IsNotExist(err) {
		// Try same directory as binary (Docker production)
		tmplPath = filepath.Join("internal/mailer/templates", tmplName)
	}

	tmpl, err := template.ParseFiles(tmplPath)
	if err != nil {
		return fmt.Errorf("parse template %s: %w", tmplName, err)
	}

	var body bytes.Buffer
	if err := tmpl.Execute(&body, data); err != nil {
		return fmt.Errorf("execute template: %w", err)
	}

	// A full, well-formed header block. Date and Message-ID are not optional
	// in practice — Gmail and most filters treat mail without them as a spam
	// signal, which is what was landing the verification code in nobody's
	// inbox. domainFromAddr keeps the Message-ID host aligned with the From.
	idBytes := make([]byte, 8)
	_, _ = rand.Read(idBytes)
	messageID := fmt.Sprintf("<%s.%d@%s>", hex.EncodeToString(idBytes),
		time.Now().UnixNano(), domainFromAddr(m.from))

	var h strings.Builder
	h.WriteString("From: " + m.from + "\r\n")
	h.WriteString("To: " + to + "\r\n")
	h.WriteString("Subject: " + subject + "\r\n")
	h.WriteString("Date: " + time.Now().Format(time.RFC1123Z) + "\r\n")
	h.WriteString("Message-ID: " + messageID + "\r\n")
	h.WriteString("MIME-Version: 1.0\r\n")
	h.WriteString("Content-Type: text/html; charset=\"UTF-8\"\r\n")
	h.WriteString("Content-Transfer-Encoding: 8bit\r\n")
	h.WriteString("\r\n")

	msg := h.String() + body.String()

	addr := fmt.Sprintf("%s:%d", m.host, m.port)
	auth := smtp.PlainAuth("", m.username, m.password, m.host)

	return smtp.SendMail(addr, auth, m.username, []string{to}, []byte(msg))
}

// SendBookingConfirmation sends email after a booking is created
func (m *Mailer) SendBookingConfirmation(to string, data BookingEmailData) error {
	return m.Send(to, "Your Booking is Confirmed - One Tent", "booking_confirmation.html", data)
}

// SendPaymentSuccess sends email after payment is verified
func (m *Mailer) SendPaymentSuccess(to string, data PaymentEmailData) error {
	return m.Send(to, "Payment Received - One Tent", "payment_success.html", data)
}

// SendCancellation sends email when a booking is cancelled
func (m *Mailer) SendCancellation(to string, data CancellationEmailData) error {
	return m.Send(to, "Booking Cancelled - One Tent", "cancellation.html", data)
}

// SendRefundInitiated tells the guest their money is on its way back
func (m *Mailer) SendRefundInitiated(to string, data RefundEmailData) error {
	return m.Send(to, "Refund Initiated - One Tent", "refund_initiated.html", data)
}

// SendRefundCompleted confirms the refund has been credited
func (m *Mailer) SendRefundCompleted(to string, data RefundEmailData) error {
	return m.Send(to, "Refund Completed - One Tent", "refund_completed.html", data)
}

// SendPasswordReset sends password reset link email
func (m *Mailer) SendPasswordReset(to string, data PasswordResetEmailData) error {
	return m.Send(to, "Reset Your Password - One Tent", "password_reset.html", data)
}

// SendEmailVerification sends the signup verification code
func (m *Mailer) SendEmailVerification(to string, data EmailVerificationData) error {
	return m.Send(to, "Verify Your Email - One Tent", "email_verification.html", data)
}
