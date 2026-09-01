package middleware

import (
	"context"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

// AuditLog records every mutating admin action (anything but GET) after it
// completes, so the row reflects the actual response status — a failed
// change is logged as failed, not silently as attempted. Mount this after
// AuthRequired/AdminOnly so user_id/user_email are already in context.
func AuditLog(db *pgxpool.Pool) gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Next()

		if c.Request.Method == "GET" {
			return
		}

		email := c.GetString("user_email")
		if email == "" {
			return
		}
		var actorID *string
		if id := c.GetString("user_id"); id != "" {
			actorID = &id
		}

		// Fire-and-forget: an audit-log write failure shouldn't affect the
		// response the admin already received.
		go func(method, path, ip string, status int, actorID *string, email string) {
			db.Exec(context.Background(), `
                INSERT INTO audit_logs (id, actor_id, actor_email, method, path, status_code, ip_address, created_at)
                VALUES ($1, $2, $3, $4, $5, $6, $7, NOW())
            `, uuid.New(), actorID, email, method, path, status, ip)
		}(c.Request.Method, c.Request.URL.Path, c.ClientIP(), c.Writer.Status(), actorID, email)
	}
}
