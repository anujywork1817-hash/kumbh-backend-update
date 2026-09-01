package news

import (
	"context"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/kumbh/capsule-booking/internal/notify"
)

type Handler struct {
	db *pgxpool.Pool
}

func NewHandler(db *pgxpool.Pool) *Handler {
	return &Handler{db: db}
}

type News struct {
	ID          string    `json:"id"`
	Title       string    `json:"title"`
	Body        string    `json:"body"`
	ImageURL    *string   `json:"image_url"`
	IsPublished bool      `json:"is_published"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`

	// Set only for live-fetched articles (NewsAPI/GNews). The app uses these
	// to link out to the original article instead of rendering it as a full
	// in-app post — external.go is the only place that sets them.
	IsExternal bool    `json:"is_external"`
	SourceName *string `json:"source_name,omitempty"`
	SourceURL  *string `json:"source_url,omitempty"`
}

// List — GET /api/v1/news
// Public: admin-posted announcements merged with live Kumbh Mela news from
// NewsAPI/GNews, newest first. No auth so the news tab can load before/
// without login the same way the tent list does.
func (h *Handler) List(c *gin.Context) {
	rows, err := h.db.Query(context.Background(), `
		SELECT id, title, body, image_url, is_published, created_at, updated_at
		FROM news WHERE is_published = true
		ORDER BY created_at DESC
	`)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "error": "Failed to fetch news"})
		return
	}
	defer rows.Close()

	items := []News{}
	for rows.Next() {
		var n News
		if err := rows.Scan(&n.ID, &n.Title, &n.Body, &n.ImageURL,
			&n.IsPublished, &n.CreatedAt, &n.UpdatedAt); err != nil {
			continue
		}
		items = append(items, n)
	}

	// Best-effort: a provider outage must never take the news tab down, it
	// just falls back to whatever admin-posted announcements exist.
	items = append(items, GetExternalNews()...)
	sort.Slice(items, func(i, j int) bool {
		return items[i].CreatedAt.After(items[j].CreatedAt)
	})

	c.JSON(http.StatusOK, gin.H{"success": true, "data": items})
}

// ── Admin ────────────────────────────────────────────────────────────────

type upsertRequest struct {
	Title       string  `json:"title"       binding:"required"`
	Body        string  `json:"body"        binding:"required"`
	ImageURL    *string `json:"image_url"`
	IsPublished *bool   `json:"is_published"`
}

// ListAll — GET /api/v1/admin/news
// Includes drafts, so the admin can see what isn't live yet.
func (h *Handler) ListAll(c *gin.Context) {
	rows, err := h.db.Query(context.Background(), `
		SELECT id, title, body, image_url, is_published, created_at, updated_at
		FROM news ORDER BY created_at DESC
	`)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "error": "Failed to fetch news"})
		return
	}
	defer rows.Close()

	items := []News{}
	for rows.Next() {
		var n News
		if err := rows.Scan(&n.ID, &n.Title, &n.Body, &n.ImageURL,
			&n.IsPublished, &n.CreatedAt, &n.UpdatedAt); err != nil {
			continue
		}
		items = append(items, n)
	}

	c.JSON(http.StatusOK, gin.H{"success": true, "data": items})
}

// Create — POST /api/v1/admin/news
func (h *Handler) Create(c *gin.Context) {
	var req upsertRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": err.Error()})
		return
	}
	req.Title = strings.TrimSpace(req.Title)
	req.Body = strings.TrimSpace(req.Body)
	if req.Title == "" || req.Body == "" {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": "Title and body are required"})
		return
	}
	published := true
	if req.IsPublished != nil {
		published = *req.IsPublished
	}

	var n News
	err := h.db.QueryRow(context.Background(), `
		INSERT INTO news (id, title, body, image_url, is_published, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, NOW(), NOW())
		RETURNING id, title, body, image_url, is_published, created_at, updated_at
	`, uuid.New(), req.Title, req.Body, req.ImageURL, published).Scan(
		&n.ID, &n.Title, &n.Body, &n.ImageURL, &n.IsPublished, &n.CreatedAt, &n.UpdatedAt)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "error": "Failed to create news item"})
		return
	}

	if published {
		notify.SendToAll(h.db, "📰 "+n.Title, n.Body, "news")
	}

	c.JSON(http.StatusCreated, gin.H{"success": true, "data": n})
}

// Update — PUT /api/v1/admin/news/:id
func (h *Handler) Update(c *gin.Context) {
	id := c.Param("id")
	var req upsertRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": err.Error()})
		return
	}
	req.Title = strings.TrimSpace(req.Title)
	req.Body = strings.TrimSpace(req.Body)
	if req.Title == "" || req.Body == "" {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": "Title and body are required"})
		return
	}
	published := true
	if req.IsPublished != nil {
		published = *req.IsPublished
	}

	var n News
	err := h.db.QueryRow(context.Background(), `
		UPDATE news
		SET title = $1, body = $2, image_url = $3, is_published = $4, updated_at = NOW()
		WHERE id = $5
		RETURNING id, title, body, image_url, is_published, created_at, updated_at
	`, req.Title, req.Body, req.ImageURL, published, id).Scan(
		&n.ID, &n.Title, &n.Body, &n.ImageURL, &n.IsPublished, &n.CreatedAt, &n.UpdatedAt)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"success": false, "error": "News item not found"})
		return
	}

	c.JSON(http.StatusOK, gin.H{"success": true, "data": n})
}

// Delete — DELETE /api/v1/admin/news/:id
func (h *Handler) Delete(c *gin.Context) {
	id := c.Param("id")
	tag, err := h.db.Exec(context.Background(), `DELETE FROM news WHERE id = $1`, id)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "error": "Failed to delete news item"})
		return
	}
	if tag.RowsAffected() == 0 {
		c.JSON(http.StatusNotFound, gin.H{"success": false, "error": "News item not found"})
		return
	}

	c.JSON(http.StatusOK, gin.H{"success": true, "message": "News item deleted"})
}
