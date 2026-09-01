package settings

import (
	"context"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Handler struct {
	db *pgxpool.Pool
}

func NewHandler(db *pgxpool.Pool) *Handler {
	return &Handler{db: db}
}

// knownKeys is the whitelist of settings the app understands — Update
// silently ignores anything outside it rather than letting the admin panel
// grow the table with arbitrary keys by accident.
var knownKeys = map[string]bool{
	"support_phone":            true,
	"support_email":            true,
	"whatsapp_number":          true,
	"maintenance_mode":         true,
	"maintenance_message":      true,
	"min_advance_booking_days": true,
}

func fetchAll(ctx context.Context, db *pgxpool.Pool) (map[string]string, error) {
	rows, err := db.Query(ctx, `SELECT key, value FROM app_settings`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := map[string]string{}
	for rows.Next() {
		var k, v string
		if rows.Scan(&k, &v) == nil {
			out[k] = v
		}
	}
	return out, nil
}

// Get — GET /api/v1/settings (public, no auth — the Flutter app reads this
// on startup for maintenance-mode / support contact info).
func (h *Handler) Get(c *gin.Context) {
	values, err := fetchAll(context.Background(), h.db)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "error": "Failed to fetch settings"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": values})
}

// Update — PUT /api/v1/admin/settings. Accepts a partial map; only known
// keys present in the body are written.
func (h *Handler) Update(c *gin.Context) {
	var body map[string]string
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": err.Error()})
		return
	}

	for key, value := range body {
		if !knownKeys[key] {
			continue
		}
		_, err := h.db.Exec(context.Background(), `
            INSERT INTO app_settings (key, value, updated_at) VALUES ($1, $2, NOW())
            ON CONFLICT (key) DO UPDATE SET value = $2, updated_at = NOW()
        `, key, value)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"success": false, "error": "Failed to save " + key})
			return
		}
	}

	values, err := fetchAll(context.Background(), h.db)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "error": "Saved, but failed to reload settings"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": values})
}
