package audit

import (
	"context"
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Handler struct {
	db *pgxpool.Pool
}

func NewHandler(db *pgxpool.Pool) *Handler {
	return &Handler{db: db}
}

type LogEntry struct {
	ID         string    `json:"id"`
	ActorEmail string    `json:"actor_email"`
	Method     string    `json:"method"`
	Path       string    `json:"path"`
	StatusCode int       `json:"status_code"`
	IPAddress  *string   `json:"ip_address"`
	CreatedAt  time.Time `json:"created_at"`
}

// List — GET /api/v1/admin/audit-log?limit=100&offset=0&actor=email
func (h *Handler) List(c *gin.Context) {
	limit, err := strconv.Atoi(c.DefaultQuery("limit", "100"))
	if err != nil || limit <= 0 || limit > 500 {
		limit = 100
	}
	offset, err := strconv.Atoi(c.DefaultQuery("offset", "0"))
	if err != nil || offset < 0 {
		offset = 0
	}
	actor := c.Query("actor")

	var rows interface {
		Next() bool
		Scan(dest ...any) error
		Close()
	}
	var qErr error
	if actor != "" {
		rows, qErr = h.db.Query(context.Background(), `
            SELECT id, actor_email, method, path, status_code, ip_address, created_at
            FROM audit_logs WHERE actor_email = $1
            ORDER BY created_at DESC LIMIT $2 OFFSET $3
        `, actor, limit, offset)
	} else {
		rows, qErr = h.db.Query(context.Background(), `
            SELECT id, actor_email, method, path, status_code, ip_address, created_at
            FROM audit_logs
            ORDER BY created_at DESC LIMIT $1 OFFSET $2
        `, limit, offset)
	}
	if qErr != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "error": "Failed to fetch audit log"})
		return
	}
	defer rows.Close()

	items := []LogEntry{}
	for rows.Next() {
		var e LogEntry
		if rows.Scan(&e.ID, &e.ActorEmail, &e.Method, &e.Path, &e.StatusCode, &e.IPAddress, &e.CreatedAt) == nil {
			items = append(items, e)
		}
	}

	c.JSON(http.StatusOK, gin.H{"success": true, "data": items})
}
