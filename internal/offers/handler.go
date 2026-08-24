package offers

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

type Offer struct {
	ID           string    `json:"id"`
	Title        string    `json:"title"`
	Description  string    `json:"description"`
	DiscountText string    `json:"discount_text,omitempty"`
	ImageURL     *string   `json:"image_url"`
	ValidUntil   *string   `json:"valid_until,omitempty"` // YYYY-MM-DD
	IsActive     bool      `json:"is_active"`
	CreatedAt    time.Time `json:"created_at"`
	UpdatedAt    time.Time `json:"updated_at"`
}

// List — GET /api/v1/offers
// Public: active offers that haven't expired, newest first. No auth so the
// home screen banner can load the same way tents/news do.
func (h *Handler) List(c *gin.Context) {
	rows, err := h.db.Query(context.Background(), `
		SELECT id, title, description, COALESCE(discount_text, ''), image_url,
		       valid_until, is_active, created_at, updated_at
		FROM offers
		WHERE is_active = true AND (valid_until IS NULL OR valid_until >= CURRENT_DATE)
		ORDER BY created_at DESC
	`)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "error": "Failed to fetch offers"})
		return
	}
	defer rows.Close()

	items := []Offer{}
	for rows.Next() {
		var o Offer
		var validUntil *time.Time
		if err := rows.Scan(&o.ID, &o.Title, &o.Description, &o.DiscountText, &o.ImageURL,
			&validUntil, &o.IsActive, &o.CreatedAt, &o.UpdatedAt); err != nil {
			continue
		}
		if validUntil != nil {
			s := validUntil.Format("2006-01-02")
			o.ValidUntil = &s
		}
		items = append(items, o)
	}

	c.JSON(http.StatusOK, gin.H{"success": true, "data": items})
}

// ── Admin ────────────────────────────────────────────────────────────────

type upsertRequest struct {
	Title        string  `json:"title"       binding:"required"`
	Description  string  `json:"description" binding:"required"`
	DiscountText string  `json:"discount_text"`
	ImageURL     *string `json:"image_url"`
	ValidUntil   *string `json:"valid_until"` // YYYY-MM-DD or omitted/null
	IsActive     *bool   `json:"is_active"`
}

func (r *upsertRequest) validate() string {
	r.Title = strings.TrimSpace(r.Title)
	r.Description = strings.TrimSpace(r.Description)
	if r.Title == "" {
		return "Title is required"
	}
	if r.Description == "" {
		return "Description is required"
	}
	if r.ValidUntil != nil && *r.ValidUntil != "" {
		if _, err := time.Parse("2006-01-02", *r.ValidUntil); err != nil {
			return "Valid until must be in YYYY-MM-DD format"
		}
	} else {
		r.ValidUntil = nil
	}
	return ""
}

// ListAll — GET /api/v1/admin/offers
// Includes inactive/expired offers, so the admin can see what isn't live.
func (h *Handler) ListAll(c *gin.Context) {
	rows, err := h.db.Query(context.Background(), `
		SELECT id, title, description, COALESCE(discount_text, ''), image_url,
		       valid_until, is_active, created_at, updated_at
		FROM offers ORDER BY created_at DESC
	`)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "error": "Failed to fetch offers"})
		return
	}
	defer rows.Close()

	items := []Offer{}
	for rows.Next() {
		var o Offer
		var validUntil *time.Time
		if err := rows.Scan(&o.ID, &o.Title, &o.Description, &o.DiscountText, &o.ImageURL,
			&validUntil, &o.IsActive, &o.CreatedAt, &o.UpdatedAt); err != nil {
			continue
		}
		if validUntil != nil {
			s := validUntil.Format("2006-01-02")
			o.ValidUntil = &s
		}
		items = append(items, o)
	}

	c.JSON(http.StatusOK, gin.H{"success": true, "data": items})
}

// Create — POST /api/v1/admin/offers
func (h *Handler) Create(c *gin.Context) {
	var req upsertRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": err.Error()})
		return
	}
	if problem := req.validate(); problem != "" {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": problem})
		return
	}
	active := true
	if req.IsActive != nil {
		active = *req.IsActive
	}

	var o Offer
	var validUntil *time.Time
	err := h.db.QueryRow(context.Background(), `
		INSERT INTO offers (id, title, description, discount_text, image_url, valid_until, is_active, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, NOW(), NOW())
		RETURNING id, title, description, COALESCE(discount_text, ''), image_url, valid_until, is_active, created_at, updated_at
	`, uuid.New(), req.Title, req.Description, req.DiscountText, req.ImageURL, req.ValidUntil, active).Scan(
		&o.ID, &o.Title, &o.Description, &o.DiscountText, &o.ImageURL, &validUntil, &o.IsActive, &o.CreatedAt, &o.UpdatedAt)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "error": "Failed to create offer"})
		return
	}
	if validUntil != nil {
		s := validUntil.Format("2006-01-02")
		o.ValidUntil = &s
	}

	c.JSON(http.StatusCreated, gin.H{"success": true, "data": o})
}

// Update — PUT /api/v1/admin/offers/:id
func (h *Handler) Update(c *gin.Context) {
	id := c.Param("id")
	var req upsertRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": err.Error()})
		return
	}
	if problem := req.validate(); problem != "" {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": problem})
		return
	}
	active := true
	if req.IsActive != nil {
		active = *req.IsActive
	}

	var o Offer
	var validUntil *time.Time
	err := h.db.QueryRow(context.Background(), `
		UPDATE offers
		SET title = $1, description = $2, discount_text = $3, image_url = $4,
		    valid_until = $5, is_active = $6, updated_at = NOW()
		WHERE id = $7
		RETURNING id, title, description, COALESCE(discount_text, ''), image_url, valid_until, is_active, created_at, updated_at
	`, req.Title, req.Description, req.DiscountText, req.ImageURL, req.ValidUntil, active, id).Scan(
		&o.ID, &o.Title, &o.Description, &o.DiscountText, &o.ImageURL, &validUntil, &o.IsActive, &o.CreatedAt, &o.UpdatedAt)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"success": false, "error": "Offer not found"})
		return
	}
	if validUntil != nil {
		s := validUntil.Format("2006-01-02")
		o.ValidUntil = &s
	}

	c.JSON(http.StatusOK, gin.H{"success": true, "data": o})
}

// Delete — DELETE /api/v1/admin/offers/:id
func (h *Handler) Delete(c *gin.Context) {
	id := c.Param("id")
	tag, err := h.db.Exec(context.Background(), `DELETE FROM offers WHERE id = $1`, id)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "error": "Failed to delete offer"})
		return
	}
	if tag.RowsAffected() == 0 {
		c.JSON(http.StatusNotFound, gin.H{"success": false, "error": "Offer not found"})
		return
	}

	c.JSON(http.StatusOK, gin.H{"success": true, "message": "Offer deleted"})
}
