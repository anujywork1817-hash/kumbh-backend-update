package mailer

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"html/template"
	"net/smtp"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// NoShowEmailData is used in noshow_warning.html
type NoShowEmailData struct {
	GuestName    string
	BookingRef   string
	TentName     string
	CheckIn      string
	CancelBy     string
	SupportEmail string
	SupportPhone string
}

// SendNoShowWarning emails the warning with the Terms & Conditions PDF
// (internal/mailer/templates/terms.pdf) attached. If the PDF is missing the
// email is still sent without it.
func (m *Mailer) SendNoShowWarning(to string, data NoShowEmailData) error {
	if data.SupportEmail == "" && data.SupportPhone == "" {
		data.SupportEmail, data.SupportPhone = SupportContact()
	}
	dir := filepath.Join("internal", "mailer", "templates")
	tmpl, err := template.ParseFiles(filepath.Join(dir, "noshow_warning.html"))
	if err != nil {
		return fmt.Errorf("parse template: %w", err)
	}
	var body bytes.Buffer
	if err := tmpl.Execute(&body, data); err != nil {
		return fmt.Errorf("execute template: %w", err)
	}
	pdf, perr := os.ReadFile(filepath.Join(dir, "terms.pdf"))
	if perr != nil {
		fmt.Printf("no-show email: terms.pdf missing, sending without attachment: %v\n", perr)
	}

	idBytes := make([]byte, 8)
	_, _ = rand.Read(idBytes)
	messageID := fmt.Sprintf("<%s.%d@%s>", hex.EncodeToString(idBytes), time.Now().UnixNano(), domainFromAddr(m.from))
	boundary := "kumbh-" + hex.EncodeToString(idBytes)

	var b strings.Builder
	b.WriteString("From: " + m.from + "\r\n")
	b.WriteString("To: " + to + "\r\n")
	b.WriteString("Subject: Action needed - you have not arrived for your booking - One Tent\r\n")
	b.WriteString("Date: " + time.Now().Format(time.RFC1123Z) + "\r\n")
	b.WriteString("Message-ID: " + messageID + "\r\n")
	b.WriteString("MIME-Version: 1.0\r\n")
	b.WriteString("Content-Type: multipart/mixed; boundary=\"" + boundary + "\"\r\n\r\n")

	b.WriteString("--" + boundary + "\r\n")
	b.WriteString("Content-Type: text/html; charset=\"UTF-8\"\r\n")
	b.WriteString("Content-Transfer-Encoding: 8bit\r\n\r\n")
	b.WriteString(body.String() + "\r\n")

	if perr == nil {
		b.WriteString("--" + boundary + "\r\n")
		b.WriteString("Content-Type: application/pdf; name=\"Terms-and-Conditions.pdf\"\r\n")
		b.WriteString("Content-Transfer-Encoding: base64\r\n")
		b.WriteString("Content-Disposition: attachment; filename=\"Terms-and-Conditions.pdf\"\r\n\r\n")
		enc := base64.StdEncoding.EncodeToString(pdf)
		for len(enc) > 76 {
			b.WriteString(enc[:76] + "\r\n")
			enc = enc[76:]
		}
		b.WriteString(enc + "\r\n")
	}
	b.WriteString("--" + boundary + "--\r\n")

	addr := fmt.Sprintf("%s:%d", m.host, m.port)
	auth := smtp.PlainAuth("", m.username, m.password, m.host)
	return smtp.SendMail(addr, auth, m.username, []string{to}, []byte(b.String()))
}
