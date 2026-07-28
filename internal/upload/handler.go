package upload

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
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

// UploadPassport handles passport/ID image upload for a user
func (h *Handler) UploadPassport(c *gin.Context) {
	userID := c.GetString("user_id")

	file, header, err := c.Request.FormFile("passport")
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": "No file uploaded. Use field name 'passport'"})
		return
	}
	defer file.Close()

	// Validate file type
	ext := strings.ToLower(filepath.Ext(header.Filename))
	allowed := map[string]bool{".jpg": true, ".jpeg": true, ".png": true, ".pdf": true}
	if !allowed[ext] {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": "Only JPG, PNG, PDF files are allowed"})
		return
	}

	// Validate file size (max 5MB)
	if header.Size > 5*1024*1024 {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": "File size must be under 5MB"})
		return
	}

	// Create uploads directory if not exists
	uploadDir := "uploads/passports"
	if err := os.MkdirAll(uploadDir, 0755); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "error": "Failed to create upload directory"})
		return
	}

	// Generate unique filename
	filename := fmt.Sprintf("%s_%d%s", userID, time.Now().UnixNano(), ext)
	savePath := filepath.Join(uploadDir, filename)

	// Save file
	if err := c.SaveUploadedFile(header, savePath); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "error": "Failed to save file"})
		return
	}

	// Store a host-relative path. An absolute URL baked in at upload time is
	// wrong for every other caller: the phone, the admin console on another
	// host, and any future domain change. Clients resolve this against the API
	// origin they are already using.
	passportURL := fmt.Sprintf("/uploads/passports/%s", filename)

	// Re-uploading clears the previous review, so a rejected guest who sends a
	// better photo goes back into the queue instead of staying rejected.
	_, err = h.db.Exec(context.Background(), `
		UPDATE users
		SET passport_url = $1,
		    passport_status = 'uploaded',
		    passport_verified_at = NULL,
		    passport_reject_note = NULL,
		    is_verified = FALSE,
		    updated_at = NOW()
		WHERE id = $2
	`, passportURL, userID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "error": "Failed to update user record"})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "Passport uploaded successfully. It will be verified within 24 hours.",
		"data": gin.H{
			"passport_url":    passportURL,
			"passport_status": "uploaded",
		},
	})
}

// GetPassportStatus returns the current passport verification status, including
// why it was rejected so the guest knows what to fix before re-uploading.
func (h *Handler) GetPassportStatus(c *gin.Context) {
	userID := c.GetString("user_id")

	var passportURL *string
	var verifiedAt *time.Time
	var passportStatus, rejectNote string
	err := h.db.QueryRow(context.Background(), `
		SELECT passport_url,
		       COALESCE(passport_status, 'none'),
		       COALESCE(passport_reject_note, ''),
		       passport_verified_at
		FROM users WHERE id = $1
	`, userID).Scan(&passportURL, &passportStatus, &rejectNote, &verifiedAt)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"success": false, "error": "User not found"})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data": gin.H{
			"passport_url":         normalizeUploadPath(passportURL),
			"passport_status":      passportStatus,
			"passport_reject_note": rejectNote,
			"passport_verified_at": verifiedAt,
			"can_reupload":         passportStatus != "verified",
			"message":              passportStatusMessage(passportStatus, rejectNote),
		},
	})
}

// passportStatusMessage is the single source of truth for the guest-facing
// wording, so the app and any future client stay in step.
func passportStatusMessage(status, rejectNote string) string {
	switch status {
	case "verified":
		return "Your passport has been verified. You're all set."
	case "rejected":
		if rejectNote != "" {
			return "Your passport was rejected: " + rejectNote + " Please upload a clearer photo."
		}
		return "Your passport was rejected. Please upload a clearer photo."
	case "uploaded":
		return "Your passport is under review. This usually takes up to 24 hours."
	default:
		return "Upload your passport to complete verification."
	}
}

// normalizeUploadPath tolerates rows written before uploads became relative,
// so an old absolute URL still resolves against the caller's own host.
func normalizeUploadPath(raw *string) *string {
	if raw == nil || *raw == "" {
		return nil
	}
	v := *raw
	if i := strings.Index(v, "/uploads/"); i > 0 {
		v = v[i:]
		return &v
	}
	return &v
}
