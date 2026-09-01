package events

import (
	"context"
	"fmt"
	"net/http"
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

var validTypes = map[string]bool{"snan": true, "festival": true, "general": true}

type Event struct {
	ID          string    `json:"id"`
	Title       string    `json:"title"`
	Description string    `json:"description"`
	EventDate   string    `json:"event_date"` // YYYY-MM-DD
	EventType   string    `json:"event_type"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

// List — GET /api/v1/events
// Public, chronological. No auth so the calendar can load the same way the
// tent list and news feed do.
func (h *Handler) List(c *gin.Context) {
	rows, err := h.db.Query(context.Background(), `
		SELECT id, title, COALESCE(description, ''), event_date, event_type, created_at, updated_at
		FROM kumbh_events
		ORDER BY event_date ASC
	`)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "error": "Failed to fetch events"})
		return
	}
	defer rows.Close()

	items := []Event{}
	for rows.Next() {
		var e Event
		var d time.Time
		if err := rows.Scan(&e.ID, &e.Title, &e.Description, &d, &e.EventType,
			&e.CreatedAt, &e.UpdatedAt); err != nil {
			continue
		}
		e.EventDate = d.Format("2006-01-02")
		items = append(items, e)
	}

	c.JSON(http.StatusOK, gin.H{"success": true, "data": items})
}

// ── Admin ────────────────────────────────────────────────────────────────

type upsertRequest struct {
	Title       string `json:"title"       binding:"required"`
	Description string `json:"description"`
	EventDate   string `json:"event_date"  binding:"required"` // YYYY-MM-DD
	EventType   string `json:"event_type"`
}

func (r *upsertRequest) validate() string {
	r.Title = strings.TrimSpace(r.Title)
	if r.Title == "" {
		return "Title is required"
	}
	if _, err := time.Parse("2006-01-02", r.EventDate); err != nil {
		return "Event date must be in YYYY-MM-DD format"
	}
	if r.EventType == "" {
		r.EventType = "general"
	}
	if !validTypes[r.EventType] {
		return "Event type must be snan, festival, or general"
	}
	return ""
}

// ListAll — GET /api/v1/admin/events (same as List; kept for symmetry with
// news/tents admin routes and room for a future draft/hidden flag).
func (h *Handler) ListAll(c *gin.Context) {
	h.List(c)
}

// Create — POST /api/v1/admin/events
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

	var e Event
	var d time.Time
	err := h.db.QueryRow(context.Background(), `
		INSERT INTO kumbh_events (id, title, description, event_date, event_type, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, NOW(), NOW())
		RETURNING id, title, description, event_date, event_type, created_at, updated_at
	`, uuid.New(), req.Title, req.Description, req.EventDate, req.EventType).Scan(
		&e.ID, &e.Title, &e.Description, &d, &e.EventType, &e.CreatedAt, &e.UpdatedAt)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "error": "Failed to create event"})
		return
	}
	e.EventDate = d.Format("2006-01-02")

	c.JSON(http.StatusCreated, gin.H{"success": true, "data": e})
}

// Update — PUT /api/v1/admin/events/:id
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

	var e Event
	var d time.Time
	err := h.db.QueryRow(context.Background(), `
		UPDATE kumbh_events
		SET title = $1, description = $2, event_date = $3, event_type = $4, updated_at = NOW()
		WHERE id = $5
		RETURNING id, title, description, event_date, event_type, created_at, updated_at
	`, req.Title, req.Description, req.EventDate, req.EventType, id).Scan(
		&e.ID, &e.Title, &e.Description, &d, &e.EventType, &e.CreatedAt, &e.UpdatedAt)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"success": false, "error": "Event not found"})
		return
	}
	e.EventDate = d.Format("2006-01-02")

	c.JSON(http.StatusOK, gin.H{"success": true, "data": e})
}

// Delete — DELETE /api/v1/admin/events/:id
func (h *Handler) Delete(c *gin.Context) {
	id := c.Param("id")
	tag, err := h.db.Exec(context.Background(), `DELETE FROM kumbh_events WHERE id = $1`, id)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "error": "Failed to delete event"})
		return
	}
	if tag.RowsAffected() == 0 {
		c.JSON(http.StatusNotFound, gin.H{"success": false, "error": "Event not found"})
		return
	}

	c.JSON(http.StatusOK, gin.H{"success": true, "message": "Event deleted"})
}

// ── Guest reminders ─────────────────────────────────────────────────────

type reminderRequest struct {
	// Hours before the event (00:00 on event_date) to send the push.
	// 24 = "remind me the day before".
	LeadHours int `json:"lead_hours"`
}

// SetReminder — POST /api/v1/events/:id/reminder (authenticated). Upserts,
// so tapping "remind me" again with a different lead time just changes it
// rather than erroring or creating a duplicate.
func (h *Handler) SetReminder(c *gin.Context) {
	userID := c.GetString("user_id")
	eventID := c.Param("id")

	var req reminderRequest
	_ = c.ShouldBindJSON(&req)
	if req.LeadHours <= 0 {
		req.LeadHours = 24
	}

	var exists bool
	if err := h.db.QueryRow(context.Background(),
		`SELECT EXISTS (SELECT 1 FROM kumbh_events WHERE id = $1)`, eventID,
	).Scan(&exists); err != nil || !exists {
		c.JSON(http.StatusNotFound, gin.H{"success": false, "error": "Event not found"})
		return
	}

	_, err := h.db.Exec(context.Background(), `
        INSERT INTO event_reminders (id, user_id, event_id, lead_hours, sent)
        VALUES ($1, $2, $3, $4, false)
        ON CONFLICT (user_id, event_id)
        DO UPDATE SET lead_hours = $4, sent = false
    `, uuid.New(), userID, eventID, req.LeadHours)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "error": "Failed to set reminder"})
		return
	}

	c.JSON(http.StatusOK, gin.H{"success": true, "message": "Reminder set"})
}

// RemoveReminder — DELETE /api/v1/events/:id/reminder (authenticated).
func (h *Handler) RemoveReminder(c *gin.Context) {
	userID := c.GetString("user_id")
	eventID := c.Param("id")
	h.db.Exec(context.Background(),
		`DELETE FROM event_reminders WHERE user_id = $1 AND event_id = $2`,
		userID, eventID)
	c.JSON(http.StatusOK, gin.H{"success": true, "message": "Reminder removed"})
}

// GetReminder — GET /api/v1/events/:id/reminder (authenticated). Lets the
// calendar screen show "reminder set for X hours before" instead of a bare
// toggle with no memory of what was chosen.
func (h *Handler) GetReminder(c *gin.Context) {
	userID := c.GetString("user_id")
	eventID := c.Param("id")

	var leadHours int
	err := h.db.QueryRow(context.Background(),
		`SELECT lead_hours FROM event_reminders WHERE user_id = $1 AND event_id = $2`,
		userID, eventID,
	).Scan(&leadHours)
	if err != nil {
		c.JSON(http.StatusOK, gin.H{"success": true, "data": nil})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data":    gin.H{"lead_hours": leadHours},
	})
}

// StartReminderSweeper periodically fires any snan/event reminder whose
// lead time has arrived. Call once at startup; runs for the life of the
// process.
func (h *Handler) StartReminderSweeper(ctx context.Context) {
	ticker := time.NewTicker(30 * time.Minute)
	go func() {
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				h.fireDueReminders(ctx)
			}
		}
	}()
}

func (h *Handler) fireDueReminders(ctx context.Context) {
	rows, err := h.db.Query(ctx, `
        UPDATE event_reminders er
        SET sent = true
        FROM kumbh_events ke
        WHERE er.event_id = ke.id
          AND er.sent = false
          AND ke.event_date::timestamptz - (er.lead_hours || ' hours')::interval <= NOW()
          -- Don't fire for a date that's already passed — a guest who sets
          -- a reminder late shouldn't get a push for something already over.
          AND ke.event_date >= CURRENT_DATE
        RETURNING er.user_id, ke.title, ke.event_date
    `)
	if err != nil {
		fmt.Printf("Event reminder sweep failed: %v\n", err)
		return
	}

	type due struct {
		userID, title string
		eventDate     time.Time
	}
	var items []due
	for rows.Next() {
		var d due
		if rows.Scan(&d.userID, &d.title, &d.eventDate) == nil {
			items = append(items, d)
		}
	}
	rows.Close()

	for _, d := range items {
		notify.SendToUser(h.db, d.userID,
			"🙏 "+d.title+" is coming up",
			fmt.Sprintf("Reminder: %s is on %s.", d.title, d.eventDate.Format("Jan 2, 2006")),
			"event",
		)
	}
}
