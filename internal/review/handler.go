   package review

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Handler struct {
	db *pgxpool.Pool
}

func NewHandler(db *pgxpool.Pool) *Handler {
	return &Handler{db: db}
}

type CreateReviewRequest struct {
	Rating  int    `json:"rating" binding:"required,min=1,max=5"`
	Comment string `json:"comment"`
}

// Create — POST /api/v1/bookings/:id/review (authenticated). Ties the
// review to a specific booking rather than letting anyone review any tent —
// only a booking that's actually confirmed (or completed) and belongs to
// the requesting guest qualifies. Submitting again for the same booking
// updates the existing review rather than creating a duplicate.
func (h *Handler) Create(c *gin.Context) {
	userID := c.GetString("user_id")
	bookingID := c.Param("id")

	var req CreateReviewRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": err.Error()})
		return
	}
  
	var tentID, status string
	err := h.db.QueryRow(context.Background(),
		`SELECT tent_id, status FROM bookings WHERE id = $1 AND user_id = $2`,
		bookingID, userID,
	).Scan(&tentID, &status)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"success": false, "error": "Booking not found"})
		return
	}
	if status != "confirmed" && status != "completed" {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": "Only confirmed bookings can be reviewed"})
		return
	}

	_, err = h.db.Exec(context.Background(), `
        INSERT INTO tent_reviews (id, booking_id, tent_id, user_id, rating, comment)
        VALUES ($1, $2, $3, $4, $5, $6)
        ON CONFLICT (booking_id) DO UPDATE SET
            rating = EXCLUDED.rating, comment = EXCLUDED.comment, updated_at = NOW()
    `, uuid.New().String(), bookingID, tentID, userID, req.Rating, strings.TrimSpace(req.Comment))
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "error": "Failed to save review"})
		return
	}

	c.JSON(http.StatusOK, gin.H{"success": true, "message": "Review submitted"})
}

// GetForBooking — GET /api/v1/bookings/:id/review (authenticated). Lets the
// booking detail screen show "you already reviewed this" and prefill it,
// rather than the guest re-typing a review they already left.
func (h *Handler) GetForBooking(c *gin.Context) {
	userID := c.GetString("user_id")
	bookingID := c.Param("id")

	var rating int
	var comment string
	err := h.db.QueryRow(context.Background(), `
        SELECT tr.rating, tr.comment
        FROM tent_reviews tr
        JOIN bookings b ON b.id = tr.booking_id
        WHERE tr.booking_id = $1 AND b.user_id = $2
    `, bookingID, userID).Scan(&rating, &comment)
	if err != nil {
		c.JSON(http.StatusOK, gin.H{"success": true, "data": nil})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data":    gin.H{"rating": rating, "comment": comment},
	})
}

// MyReviewableBooking — GET /api/v1/tents/:id/my-review-booking
// (authenticated). Reviews are tied to a real stay, not just "anyone
// browsing this tent" — so the tent detail screen's "Write a Review" button
// needs to know whether this guest actually has a confirmed/completed
// booking for this tent before it can offer one. Picks whichever qualifying
// booking is most recent; if this guest already reviewed it, also reports
// that so the screen can say "Edit your review" instead.
func (h *Handler) MyReviewableBooking(c *gin.Context) {
	userID := c.GetString("user_id")
	tentID := c.Param("id")

	var bookingID string
	err := h.db.QueryRow(context.Background(), `
        SELECT id FROM bookings
        WHERE tent_id = $1 AND user_id = $2 AND status IN ('confirmed', 'completed')
        ORDER BY created_at DESC LIMIT 1
    `, tentID, userID).Scan(&bookingID)
	if err != nil {
		c.JSON(http.StatusOK, gin.H{"success": true, "data": nil})
		return
	}

	var alreadyReviewed bool
	h.db.QueryRow(context.Background(),
		`SELECT EXISTS(SELECT 1 FROM tent_reviews WHERE booking_id = $1)`, bookingID,
	).Scan(&alreadyReviewed)

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data": gin.H{
			"booking_id":       bookingID,
			"already_reviewed": alreadyReviewed,
		},
	})
}

type reviewOut struct {
	Rating    int       `json:"rating"`
	Comment   string    `json:"comment"`
	CreatedAt time.Time `json:"created_at"`
	GuestName string    `json:"guest_name"`
}

// ListForTent — GET /api/v1/tents/:id/reviews (public). What other guests
// see while browsing or booking this tent.
func (h *Handler) ListForTent(c *gin.Context) {
	tentID := c.Param("id")

	rows, err := h.db.Query(context.Background(), `
        SELECT tr.rating, tr.comment, tr.created_at, u.name
        FROM tent_reviews tr
        JOIN users u ON u.id = tr.user_id
        WHERE tr.tent_id = $1
        ORDER BY tr.created_at DESC
        LIMIT 50
    `, tentID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "error": "Failed to load reviews"})
		return
	}
	defer rows.Close()

	reviews := []reviewOut{}
	var sum int
	for rows.Next() {
		var r reviewOut
		var fullName string
		if err := rows.Scan(&r.Rating, &r.Comment, &r.CreatedAt, &fullName); err != nil {
			continue
		}
		// First name only on a public listing — a full name next to a
		// star rating isn't something a guest signed up to publish.
		r.GuestName = strings.TrimSpace(strings.SplitN(fullName, " ", 2)[0])
		if r.GuestName == "" {
			r.GuestName = "Guest"
		}
		reviews = append(reviews, r)
		sum += r.Rating
	}

	var average float64
	if len(reviews) > 0 {
		average = float64(sum) / float64(len(reviews))
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data": gin.H{
			"reviews":        reviews,
			"average_rating": average,
			"total_reviews":  len(reviews),
		},
	})
}
