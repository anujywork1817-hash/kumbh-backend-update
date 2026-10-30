package booking

import (
	"net/http"

	"github.com/gin-gonic/gin"
)

// BlockCancelAfterCheckin stops a guest from cancelling a stay they have
// already checked in to. It runs before CancelBooking and only reads.
func (h *Handler) BlockCancelAfterCheckin(c *gin.Context) {
	var checkedIn bool
	err := h.db.QueryRow(c.Request.Context(),
		`SELECT checked_in_at IS NOT NULL FROM bookings WHERE id = $1 AND user_id = $2`,
		c.Param("id"), c.GetString("user_id")).Scan(&checkedIn)
	if err == nil && checkedIn {
		c.AbortWithStatusJSON(http.StatusBadRequest, gin.H{
			"success": false,
			"error":   "This booking cannot be cancelled after check-in. Please contact the desk if you need help.",
		})
		return
	}
	c.Next()
}
