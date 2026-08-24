package mailer

import (
	"encoding/base64"

	qrcode "github.com/skip2/go-qrcode"
)

// QRDataURI renders token as a PNG QR code and returns it as a base64 data
// URI, ready to drop straight into an <img src="..."> — no file storage or
// separate hosting needed. Returns "" if encoding fails, which the caller
// treats as "no QR block" rather than a fatal email-send error.
func QRDataURI(token string) string {
	if token == "" {
		return ""
	}
	png, err := qrcode.Encode(token, qrcode.Medium, 320)
	if err != nil {
		return ""
	}
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(png)
}
