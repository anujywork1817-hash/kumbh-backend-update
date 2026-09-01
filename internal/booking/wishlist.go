package booking

import (
	"context"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/kumbh/capsule-booking/internal/notify"
)

// Wishlist lives in the booking package so it can reuse Tent and
// scanTextArray — the saved-tents list must deserialize into exactly the
// same client-side model as GET /tents, or the app's tent cards break.

// ListWishlist — GET /api/v1/wishlist
// Returns the full tent record for each saved tent, newest save first, so the
// app can render normal tent cards without a second round trip per tent.
func (h *Handler) ListWishlist(c *gin.Context) {
	userID := c.GetString("user_id")

	rows, err := h.db.Query(context.Background(), `
		SELECT t.id, t.tent_number, t.type, t.description, t.capacity,
		       t.price_per_day, t.location, t.amenities, t.image_urls, t.is_active
		FROM wishlists w
		JOIN tents t ON t.id = w.tent_id
		WHERE w.user_id = $1 AND t.is_active = true
		ORDER BY w.created_at DESC
	`, userID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "error": "Failed to fetch wishlist"})
		return
	}
	defer rows.Close()

	tents := []Tent{}
	for rows.Next() {
		var t Tent
		var amenities, imageURLs pgtype.Array[pgtype.Text]
		if err := rows.Scan(&t.ID, &t.TentNumber, &t.Type, &t.Description,
			&t.Capacity, &t.PricePerDay, &t.Location,
			&amenities, &imageURLs, &t.IsActive); err != nil {
			continue
		}
		t.Amenities = scanTextArray(amenities)
		t.ImageURLs = scanTextArray(imageURLs)
		tents = append(tents, t)
	}

	c.JSON(http.StatusOK, gin.H{"success": true, "data": tents})
}

// AddWishlist — POST /api/v1/wishlist/:tent_id
// Idempotent: saving an already-saved tent succeeds without creating a
// duplicate, so a double-tap on the heart can't error.
func (h *Handler) AddWishlist(c *gin.Context) {
	userID := c.GetString("user_id")
	tentID := c.Param("tent_id")

	var exists bool
	if err := h.db.QueryRow(context.Background(),
		`SELECT EXISTS (SELECT 1 FROM tents WHERE id = $1 AND is_active = true)`,
		tentID).Scan(&exists); err != nil || !exists {
		c.JSON(http.StatusNotFound, gin.H{"success": false, "error": "Tent not found"})
		return
	}

	tag, err := h.db.Exec(context.Background(), `
		INSERT INTO wishlists (user_id, tent_id)
		VALUES ($1, $2)
		ON CONFLICT (user_id, tent_id) DO NOTHING
	`, userID, tentID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "error": "Failed to save tent"})
		return
	}

	// Only on an actual new save, not every idempotent re-call — tapping an
	// already-saved heart shouldn't re-push the same confirmation.
	if tag.RowsAffected() > 0 {
		notify.SendToUser(h.db, userID, "Saved to your wishlist! ❤️",
			"You can find it anytime in your Wishlist.", "wishlist")
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "Tent saved to your wishlist",
		"data":    gin.H{"tent_id": tentID, "saved": true},
	})
}

// RemoveWishlist — DELETE /api/v1/wishlist/:tent_id
// Also idempotent: removing something already gone is still a success, so the
// heart can't get stuck if the app and server briefly disagree.
func (h *Handler) RemoveWishlist(c *gin.Context) {
	userID := c.GetString("user_id")
	tentID := c.Param("tent_id")

	if _, err := h.db.Exec(context.Background(),
		`DELETE FROM wishlists WHERE user_id = $1 AND tent_id = $2`,
		userID, tentID); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "error": "Failed to remove tent"})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "Tent removed from your wishlist",
		"data":    gin.H{"tent_id": tentID, "saved": false},
	})
}
