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

// MarkRead marks a single notification as read — tapping it in the list is
// what should clear its unread dot, not just the "Mark all read" bulk
// action. Scoped to user_id so a guest can't mark someone else's read by
// guessing an id.
func (h *Handler) MarkRead(c *gin.Context) {
	userID := c.GetString("user_id")
	id := c.Param("id")
	tag, err := h.db.Exec(context.Background(), `
		UPDATE notifications SET is_read = TRUE WHERE id = $1 AND user_id = $2
	`, id, userID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "error": "Failed to update notification"})
		return
	}
	if tag.RowsAffected() == 0 {
		c.JSON(http.StatusNotFound, gin.H{"success": false, "error": "Notification not found"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "message": "Notification marked as read"})
}

type broadcastRequest struct {
	Title       string `json:"title" binding:"required"`
	Body        string `json:"body" binding:"required"`
	Type        string `json:"type"`         // defaults to "announcement"
	TargetEmail string `json:"target_email"` // optional — single guest instead of everyone
}

// Broadcast — POST /api/v1/admin/notifications/broadcast. Sends a push (plus
// the matching in-app notification row) either to one guest, by email, or to
// every guest with a device registered.
func (h *Handler) Broadcast(c *gin.Context) {
	var req broadcastRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": err.Error()})
		return
	}
	if req.Type == "" {
		req.Type = "announcement"
	}

	if req.TargetEmail != "" {
		var userID string
		err := h.db.QueryRow(context.Background(),
			`SELECT id FROM users WHERE email = $1`, req.TargetEmail).Scan(&userID)
		if err != nil {
			c.JSON(http.StatusNotFound, gin.H{"success": false, "error": "No guest found with that email"})
			return
		}
		SendToUser(h.db, userID, req.Title, req.Body, req.Type)
		c.JSON(http.StatusOK, gin.H{"success": true, "message": "Notification sent"})
		return
	}

	// Broadcasting to everyone can take a moment (one FCM call per guest) —
	// do it in the background and respond immediately rather than making the
	// admin's browser hang on the request.
	go SendToAll(h.db, req.Title, req.Body, req.Type)
	c.JSON(http.StatusOK, gin.H{"success": true, "message": "Broadcast started"})
}

// SendToUser saves a notification in DB (for the in-app Notifications
// screen) and sends an actual push via FCM to every device this user is
// registered on.
func SendToUser(db *pgxpool.Pool, userID, title, body, notifType string) {
	db.Exec(context.Background(), `
		INSERT INTO notifications (id, user_id, title, body, type, created_at)
		VALUES ($1, $2, $3, $4, $5, NOW())
	`, uuid.New(), userID, title, body, notifType)
	pushToUser(db, userID, title, body, notifType)
}

// SendToAll broadcasts to every registered guest — used for news posts.
// Goes through SendToUser per guest (rather than FCM's own multicast) so
// the item also lands in each guest's in-app notification list, not just as
// a push — worth doing even before FCM is configured, so news still shows
// up in-app either way.
func SendToAll(db *pgxpool.Pool, title, body, notifType string) {
	rows, err := db.Query(context.Background(), `SELECT id FROM users`)
	if err != nil {
		return
	}
	var userIDs []string
	for rows.Next() {
		var id string
		if rows.Scan(&id) == nil {
			userIDs = append(userIDs, id)
		}
	}
	rows.Close()

	for _, id := range userIDs {
		SendToUser(db, id, title, body, notifType)
	}
}
