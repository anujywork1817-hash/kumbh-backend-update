package upload

import (
	"context"
	"fmt"
	"net/http"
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

// UploadPassport handles passport/ID image upload for a user. Stored in a
// private S3 bucket (kumbh-passports-prod by default), never on local disk —
// Elastic Beanstalk's Go platform recreates the app directory from the
// source bundle on every deploy, so anything written to local disk instead
// of persistent storage was silently lost the next time the app shipped.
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

	// Generate a unique object name, then upload to the private bucket under
	// "passports/<filename>" — that key (not a URL) is what's stored in the
	// DB; SignedPassportURL() mints a fresh presigned S3 URL from it on
	// every read instead of a permanent public path.
	filename := fmt.Sprintf("%s_%d%s", userID, time.Now().UnixNano(), ext)
	key, err := putPassportObject(context.Background(), filename, file, passportContentType(ext))
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "error": "Failed to upload file"})
		return
	}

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
	`, key, userID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "error": "Failed to update user record"})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "Passport uploaded successfully. It will be verified within 24 hours.",
		"data": gin.H{
			"passport_url":    SignedPassportURL(key),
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

	// A pre-migration row (local-disk path, file now gone after a redeploy)
	// signs to "" — surface it as "none" with a nudge to re-upload rather
	// than a status that claims a photo exists when it doesn't anymore.
	signed := signedFromStored(passportURL)
	if signed == nil && passportURL != nil && *passportURL != "" && passportStatus != "verified" {
		passportStatus = "none"
		rejectNote = ""
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data": gin.H{
			"passport_url":         signed,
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

// signedFromStored turns whatever's actually in the passport_url column
// into a fresh signed S3 URL, or nil if it's empty or predates the S3
// migration (see SignedPassportURL). Exported behavior via
// upload.SignedPassportURL so other packages that read passport_url
// straight from the DB (admin listings, a guest's own profile) go through
// the same signing instead of returning a stale or dead path.
func signedFromStored(raw *string) *string {
	if raw == nil || *raw == "" {
		return nil
	}
	signed := SignedPassportURL(*raw)
	if signed == "" {
		return nil
	}
	return &signed
}
