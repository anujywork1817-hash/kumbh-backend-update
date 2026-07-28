package notify

import (
	"context"
	"net/http"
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

type SaveTokenRequest struct {
	FCMToken string `json:"fcm_token" binding:"required"`
	Platform string `json:"platform"` // android, ios, web
}

// SaveToken saves the device FCM token for push notifications
func (h *Handler) SaveToken(c *gin.Context) {
	userID := c.GetString("user_id")
	var req SaveTokenRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": err.Error()})
		return
	}

	platform := req.Platform
	if platform == "" {
		platform = "android"
	}

	_, err := h.db.Exec(context.Background(), `
		INSERT INTO device_tokens (id, user_id, fcm_token, platform, created_at, updated_at)
		VALUES ($1, $2, $3, $4, NOW(), NOW())
		ON CONFLICT (user_id, fcm_token) DO UPDATE SET updated_at = NOW(), platform = $4
	`, uuid.New(), userID, req.FCMToken, platform)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "error": "Failed to save device token"})
		return
	}

	c.JSON(http.StatusOK, gin.H{"success": true, "message": "Device token saved"})
}

// GetNotifications returns the user's notification history
func (h *Handler) GetNotifications(c *gin.Context) {
	userID := c.GetString("user_id")

	rows, err := h.db.Query(context.Background(), `
		SELECT id, title, body, type, is_read, created_at
		FROM notifications WHERE user_id = $1
		ORDER BY created_at DESC LIMIT 50
	`, userID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "error": "Failed to fetch notifications"})
		return
	}
	defer rows.Close()

	type Notification struct {
		ID        string    `json:"id"`
		Title     string    `json:"title"`
		Body      string    `json:"body"`
		Type      string    `json:"type"`
		IsRead    bool      `json:"is_read"`
		CreatedAt time.Time `json:"created_at"`
	}

	var notifications []Notification
	for rows.Next() {
		var n Notification
		if err := rows.Scan(&n.ID, &n.Title, &n.Body, &n.Type, &n.IsRead, &n.CreatedAt); err != nil {
			continue
		}
		notifications = append(notifications, n)
	}
	if notifications == nil {
		notifications = []Notification{}
	}

	c.JSON(http.StatusOK, gin.H{"success": true, "data": notifications})
}

// MarkAllRead marks all notifications as read for user
func (h *Handler) MarkAllRead(c *gin.Context) {
	userID := c.GetString("user_id")
	h.db.Exec(context.Background(), `
		UPDATE notifications SET is_read = TRUE WHERE user_id = $1
	`, userID)
	c.JSON(http.StatusOK, gin.H{"success": true, "message": "All notifications marked as read"})
}

// SendToUser saves a notification in DB (and can trigger FCM in future)
func SendToUser(db *pgxpool.Pool, userID, title, body, notifType string) {
	db.Exec(context.Background(), `
		INSERT INTO notifications (id, user_id, title, body, type, created_at)
		VALUES ($1, $2, $3, $4, $5, NOW())
	`, uuid.New(), userID, title, body, notifType)
}
