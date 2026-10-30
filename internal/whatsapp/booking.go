package whatsapp

import (
	"fmt"

	qrcode "github.com/skip2/go-qrcode"
)

// GuestInfo is one additional guest beyond the primary (paying) guest.
type GuestInfo struct {
	Name  string
	Phone string
}

// BookingMessage is everything SendBookingConfirmation needs — deliberately
// plain data (no DB handle, no gin.Context) so the caller stays in control
// of the query and this package stays testable in isolation.
type BookingMessage struct {
	Phone      string // as stored on the user row, any format
	GuestName  string
	BookingRef string
	TentName   string
	TentType   string
	CheckIn    string
	CheckOut   string
	Nights     int
	Guests     int
	AmountPaid float64
	QRToken    string
	// AdditionalGuests is empty for a solo booking, in which case the
	// message simply omits the "other guests" section.
	AdditionalGuests []GuestInfo
}

// SendBookingConfirmation sends the "thank you for booking" message followed
// by the check-in QR code, as two separate WhatsApp messages so they read in
// that order in the chat. Every failure is logged and swallowed — this is
// called from a background goroutine after payment verification, and a
// WhatsApp hiccup must never be surfaced to the guest's payment flow.
//
// Two real-world constraints this cannot route around:
//   - A business-initiated text (SendText) only delivers if the guest has
//     messaged this WhatsApp number within the last 24 hours, or an approved
//     template is used instead (see Client.SendTemplate). A brand new test
//     number has no approved templates, so until one exists, guests should
//     message the business number once to open that window.
//   - Phone numbers with too few digits (test/junk data) are skipped rather
//     than sent to the API, which would just reject them.
func SendBookingConfirmation(client *Client, msg BookingMessage) {
	if client == nil {
		return
	}
	to, ok := NormalizeIndianNumber(msg.Phone)
	if !ok {
		fmt.Printf("whatsapp: skipping booking confirmation, unusable phone %q\n", msg.Phone)
		return
	}

	if err := client.SendText(to, bookingText(msg)); err != nil {
		fmt.Printf("whatsapp: booking confirmation text failed for %s: %v\n", to, err)
	}

	if msg.QRToken == "" {
		return
	}
	png, err := qrcode.Encode(msg.QRToken, qrcode.Medium, 320)
	if err != nil {
		fmt.Printf("whatsapp: QR encode failed for booking %s: %v\n", msg.BookingRef, err)
		return
	}
	mediaID, err := client.UploadMedia(png, msg.BookingRef+".png")
	if err != nil {
		fmt.Printf("whatsapp: QR upload failed for booking %s: %v\n", msg.BookingRef, err)
		return
	}
	if err := client.SendImageByID(to, mediaID, "Show this QR code at the check-in desk."); err != nil {
		fmt.Printf("whatsapp: QR send failed for booking %s: %v\n", msg.BookingRef, err)
	}
}

func bookingText(m BookingMessage) string {
	tent := m.TentName
	if m.TentType != "" {
		tent = fmt.Sprintf("%s (%s)", m.TentName, m.TentType)
	}
	text := fmt.Sprintf(
		"🏕️ *Thank you for your booking, %s!*\n\n"+
			"Your payment is received and your tent is confirmed.\n\n"+
			"*Booking Ref:* #%s\n"+
			"*Tent:* %s\n"+
			"*Check-In:* %s\n"+
			"*Check-Out:* %s\n",
		m.GuestName, m.BookingRef, tent, m.CheckIn, m.CheckOut,
	)
	if m.Nights > 0 {
		text += fmt.Sprintf("*Duration:* %d night(s)\n", m.Nights)
	}
	if m.Guests > 0 {
		text += fmt.Sprintf("*Guests:* %d\n", m.Guests)
	}
	text += fmt.Sprintf("*Amount Paid:* ₹%.2f\n", m.AmountPaid)
	if len(m.AdditionalGuests) > 0 {
		text += "\n*Other Guests:*\n"
		for _, g := range m.AdditionalGuests {
			text += fmt.Sprintf("• %s — %s\n", g.Name, g.Phone)
		}
	}
	text += "\nWhen you arrive, open the One Tent app, go to your booking and tap *Scan Tent QR to Check In*, then scan the QR code fixed at your tent. Check-in is at 11:00 AM. We look forward to your visit! 🙏"
	return text
}
