package booking

import (
	"context"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/kumbh/capsule-booking/internal/config"
	"github.com/kumbh/capsule-booking/internal/notify"
	"github.com/kumbh/capsule-booking/internal/stay"
)

// SelfCheckIn: the guest scans the QR fixed at their tent. Business outcomes
// are HTTP 200 with data.result so the app can show a clear message:
// checked_in | already_checked_in | wrong_tent | too_early | expired | rejected
func (h *Handler) SelfCheckIn(c *gin.Context) {
	userID := c.GetString("user_id")
	id := c.Param("id")

	var req struct {
		Code string `json:"code" binding:"required"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": "code is required"})
		return
	}
	scannedTent, ok := stay.ParseTentCheckin(config.App.JWTSecret, req.Code)
	if !ok {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": "This is not a valid One Tent check-in QR"})
		return
	}

	ctx := context.Background()
	var status, tentID, bookingRef string
	var checkIn, checkOut time.Time
	var checkedInAt *time.Time
	err := h.db.QueryRow(ctx, `
SELECT status, tent_id::text, booking_ref, check_in_date, check_out_date, checked_in_at
FROM bookings WHERE id = $1 AND user_id = $2
`, id, userID).Scan(&status, &tentID, &bookingRef, &checkIn, &checkOut, &checkedInAt)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"success": false, "error": "Booking not found"})
		return
	}

	reply := func(result, msg string) {
		c.JSON(http.StatusOK, gin.H{
			"success": result == "checked_in" || result == "already_checked_in",
			"message": msg,
			"data":    gin.H{"result": result, "booking_ref": bookingRef, "checked_in_at": checkedInAt},
		})
	}

	if checkedInAt != nil {
		reply("already_checked_in", "You are already checked in. Enjoy your stay!")
		return
	}
	if status != "confirmed" {
		reply("rejected", "This booking is "+status+" and cannot be checked in.")
		return
	}
	if scannedTent != tentID {
		reply("wrong_tent", "This QR belongs to a different tent. Please scan the QR at your own tent.")
		return
	}
	now := time.Now()
	if now.Before(stay.CheckInAt(checkIn)) {
		reply("too_early", "Check-in opens on "+checkIn.Format("02 Jan 2006")+" at "+stay.CheckInLabel+".")
		return
	}
	if now.After(stay.CheckOutAt(checkOut)) {
		reply("expired", "Your stay ended at "+stay.CheckOutLabel+" on "+checkOut.Format("02 Jan 2006")+". Please contact the desk.")
		return
	}

	// Atomic: only one request can win.
	tag, err := h.db.Exec(ctx, `
UPDATE bookings SET checked_in_at = NOW(), updated_at = NOW()
WHERE id = $1 AND user_id = $2 AND status = 'confirmed' AND checked_in_at IS NULL`, id, userID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "error": "Check-in failed, please try again"})
		return
	}
	if tag.RowsAffected() == 0 {
		reply("already_checked_in", "You are already checked in. Enjoy your stay!")
		return
	}
	t := time.Now()
	checkedInAt = &t

	notify.SendToUser(h.db, userID, "Checked In",
		"Welcome! You are checked in for booking "+bookingRef+". Enjoy your stay.", "booking")
	reply("checked_in", "Checked in. Welcome!")
}
