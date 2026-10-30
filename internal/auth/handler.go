package auth

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/kumbh/capsule-booking/internal/database"
	"github.com/kumbh/capsule-booking/internal/mailer"
	"github.com/kumbh/capsule-booking/internal/models"
	"github.com/kumbh/capsule-booking/internal/upload"
	"golang.org/x/crypto/bcrypt"
)

// Mail is set from main.go so auth handler can send password reset emails
var Mail *mailer.Mailer

// ── Helpers ───────────────────────────────────────────────────────────────

func db() *pgxpool.Pool { return database.Pool }

// signedPassportURLPtr signs whatever's in the passport_url column (see
// upload.SignedPassportURL) so a guest's own profile response never carries
// the old permanent, unauthenticated /uploads/passports/... path either.
func signedPassportURLPtr(raw *string) *string {
	if raw == nil || *raw == "" {
		return nil
	}
	signed := upload.SignedPassportURL(*raw)
	return &signed
}

func randomToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

// randomCode generates a 6-digit numeric verification code — short enough to
// type on a phone keyboard, unlike the hex tokens used for password reset
// links (which are clicked, not typed).
func randomCode() (string, error) {
	b := make([]byte, 4)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	n := uint32(b[0])<<24 | uint32(b[1])<<16 | uint32(b[2])<<8 | uint32(b[3])
	return fmt.Sprintf("%06d", n%1000000), nil
}

// sendVerificationEmail generates a fresh code, stores it, and emails it in
// the background. Failures are logged and swallowed — same pattern as every
// other email send in this codebase — so a flaky SMTP provider never blocks
// registration.
func sendVerificationEmail(userID, name, email string) {
	code, err := randomCode()
	if err != nil {
		return
	}
	_, err = db().Exec(context.Background(), `
		INSERT INTO email_verification_codes (id, user_id, code, expires_at)
		VALUES ($1, $2, $3, $4)
	`, uuid.New(), userID, code, time.Now().Add(15*time.Minute))
	if err != nil {
		fmt.Printf("Failed to store verification code for %s: %v\n", email, err)
		return
	}
	if Mail == nil {
		return
	}
	go func() {
		if err := Mail.SendEmailVerification(email, mailer.EmailVerificationData{
			GuestName: name,
			Code:      code,
		}); err != nil {
			fmt.Printf("Verification email failed for %s: %v\n", email, err)
		}
	}()
}

// ── Profile image upload ────────────────────────────────────────────────
//
// Stored on local disk under uploads/profiles, same pattern as passport
// uploads — served back via the API's own /uploads static route, so it
// works without any external image-host account (previously Cloudinary,
// which silently no-opped whenever CLOUDINARY_* env vars weren't set).

func saveProfileImageLocally(fileBytes []byte, filename string) (string, error) {
	uploadDir := "uploads/profiles"
	if err := os.MkdirAll(uploadDir, 0755); err != nil {
		return "", err
	}

	savePath := filepath.Join(uploadDir, filename)
	if err := os.WriteFile(savePath, fileBytes, 0644); err != nil {
		return "", err
	}

	return fmt.Sprintf("/uploads/profiles/%s", filename), nil
}

// deleteProfileImageFile removes a previously stored profile image so replaced
// and removed pictures don't accumulate on disk. Only paths we generated are
// touched, and only the base name is used, so a tampered database value cannot
// point the delete outside uploads/profiles. Failure is ignored: an orphaned
// file is not worth failing the guest's profile update over.
func deleteProfileImageFile(url string) {
	const prefix = "/uploads/profiles/"
	if !strings.HasPrefix(url, prefix) {
		return
	}
	name := filepath.Base(strings.TrimPrefix(url, prefix))
	if name == "." || name == ".." || name == "/" {
		return
	}
	os.Remove(filepath.Join("uploads/profiles", name))
}

// validatePasswordStrength enforces the same complexity rule everywhere a
// password is set (register, reset) — the struct tags alone only checked
// length, so "aaaaaaaa" passed. Returns an empty string when the password is
// strong enough, otherwise a message safe to show the user.
func validatePasswordStrength(pw string) string {
	if len(pw) < 8 {
		return "Password must be at least 8 characters long"
	}
	hasUpper := false
	hasSpecial := false
	for _, r := range pw {
		switch {
		case r >= 'A' && r <= 'Z':
			hasUpper = true
		case (r >= '!' && r <= '/') || (r >= ':' && r <= '@') ||
			(r >= '[' && r <= '`') || (r >= '{' && r <= '~'):
			hasSpecial = true
		}
	}
	if !hasUpper {
		return "Password must contain at least one uppercase letter"
	}
	if !hasSpecial {
		return "Password must contain at least one special character (e.g. !@#$%)"
	}
	return ""
}

// ── Request structs ───────────────────────────────────────────────────────

type ForgotPasswordRequest struct {
	Email string `json:"email" binding:"required,email"`
}

type ResetPasswordRequest struct {
	Token    string `json:"token"    binding:"required"`
	Password string `json:"password" binding:"required,min=8"`
}

type VerifyEmailRequest struct {
	Code string `json:"code" binding:"required,len=6"`
}

// ── Handlers ──────────────────────────────────────────────────────────────

func Register(c *gin.Context) {
	var req models.RegisterRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": err.Error()})
		return
	}
	if msg := validatePasswordStrength(req.Password); msg != "" {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": msg})
		return
	}
	// Normalized once here so every lookup elsewhere (login, forgot-password)
	// can match on it consistently — email is case-insensitive by convention
	// and a mobile keyboard auto-capitalizing the first letter of whatever
	// the guest types next time is enough to break an exact-case match.
	req.Email = strings.ToLower(strings.TrimSpace(req.Email))

	hash, err := bcrypt.GenerateFromPassword([]byte(req.Password), bcrypt.DefaultCost)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "error": "Failed to hash password"})
		return
	}

	user := &models.User{
		ID:    uuid.New().String(),
		Name:  req.Name,
		Email: req.Email,
		Role:  models.RoleGuest,
	}

	_, err = db().Exec(context.Background(), `
		INSERT INTO users (id, name, email, password_hash, phone, nationality, country, passport_no, role, created_at, updated_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,'guest',NOW(),NOW())
	`, user.ID, user.Name, user.Email, string(hash), req.Phone, req.Nationality, req.Country, req.PassportNo)
	if err != nil {
		c.JSON(http.StatusConflict, gin.H{"success": false, "error": "Email already registered"})
		return
	}

	access, refresh, err := GenerateTokenPair(user)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "error": "Token generation failed"})
		return
	}

	sendVerificationEmail(user.ID, user.Name, user.Email)

	c.JSON(http.StatusCreated, gin.H{
		"success": true,
		"message": "Registration successful",
		"data": gin.H{
			"access_token":  access,
			"refresh_token": refresh,
			"user": gin.H{
				"id":             user.ID,
				"name":           user.Name,
				"email":          user.Email,
				"role":           user.Role,
				"email_verified": false,
			},
		},
	})
}

func Login(c *gin.Context) {
	var req models.LoginRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": err.Error()})
		return
	}

	var passwordHash string
	var emailVerified bool
	user := &models.User{}
	// LOWER() on both sides rather than just normalizing req.Email — a row
	// created before this normalization existed may still have mixed-case
	// email stored, and this way it still matches regardless.
	err := db().QueryRow(context.Background(),
		`SELECT id, name, email, role, password_hash, email_verified FROM users WHERE LOWER(email) = LOWER($1)`, req.Email,
	).Scan(&user.ID, &user.Name, &user.Email, &user.Role, &passwordHash, &emailVerified)
	if err != nil {
		c.JSON(http.StatusUnauthorized, gin.H{"success": false, "error": "invalid email or password"})
		return
	}

	if err := bcrypt.CompareHashAndPassword([]byte(passwordHash), []byte(req.Password)); err != nil {
		c.JSON(http.StatusUnauthorized, gin.H{"success": false, "error": "invalid email or password"})
		return
	}

	access, refresh, err := GenerateTokenPair(user)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "error": "Token generation failed"})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data": gin.H{
			"access_token":  access,
			"refresh_token": refresh,
			"user": gin.H{
				"id":             user.ID,
				"name":           user.Name,
				"email":          user.Email,
				"role":           user.Role,
				"email_verified": emailVerified,
			},
		},
	})
}

func RefreshToken(c *gin.Context) {
	var req struct {
		RefreshToken string `json:"refresh_token" binding:"required"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": err.Error()})
		return
	}

	claims, err := ValidateToken(req.RefreshToken)
	if err != nil {
		c.JSON(http.StatusUnauthorized, gin.H{"success": false, "error": "Invalid or expired refresh token"})
		return
	}

	user := &models.User{
		ID:   claims.UserID,
		Role: claims.Role,
	}
	access, refresh, err := GenerateTokenPair(user)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "error": "Token generation failed"})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data": gin.H{
			"access_token":  access,
			"refresh_token": refresh,
		},
	})
}

func Me(c *gin.Context) {
	userID := c.GetString("user_id")

	var passportURL, profileImageURL *string
	var passportStatus *string
	var emailVerified bool
	user := &models.User{}
	err := db().QueryRow(context.Background(), `
		SELECT id, name, email, role,
		       COALESCE(phone,''), COALESCE(nationality,''), COALESCE(country,''),
		       COALESCE(passport_no,''),
		       passport_url, passport_status, profile_image_url, email_verified
		FROM users WHERE id = $1
	`, userID).Scan(
		&user.ID, &user.Name, &user.Email, &user.Role,
		&user.Phone, &user.Nationality, &user.Country,
		&user.PassportNo,
		&passportURL, &passportStatus, &profileImageURL, &emailVerified,
	)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"success": false, "error": "User not found"})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data": gin.H{
			"id":                user.ID,
			"name":              user.Name,
			"email":             user.Email,
			"role":              user.Role,
			"phone":             user.Phone,
			"nationality":       user.Nationality,
			"country":           user.Country,
			"passport_no":       user.PassportNo,
			"passport_url":      signedPassportURLPtr(passportURL),
			"passport_status":   passportStatus,
			"profile_image_url": profileImageURL,
			"email_verified":    emailVerified,
		},
	})
}

// UpdateProfile — PATCH /api/v1/auth/profile
func UpdateProfile(c *gin.Context) {
	userID := c.GetString("user_id")

	// Try multipart first (with image), fall back to JSON (text only)
	if err := c.Request.ParseMultipartForm(5 << 20); err != nil {
		var req struct {
			Name               string `json:"name"`
			Phone              string `json:"phone"`
			RemoveProfileImage bool   `json:"remove_profile_image"`
		}
		if jsonErr := c.ShouldBindJSON(&req); jsonErr != nil {
			c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": "Invalid request"})
			return
		}
		updateNamePhone(c, userID, req.Name, req.Phone, nil, req.RemoveProfileImage)
		return
	}

	name := strings.TrimSpace(c.PostForm("name"))
	phone := strings.TrimSpace(c.PostForm("phone"))

	if name == "" {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": "Name is required"})
		return
	}

	removeImage := c.PostForm("remove_profile_image") == "true"

	var profileImageURL *string
	file, header, err := c.Request.FormFile("profile_image")
	if err == nil {
		defer file.Close()

		ext := strings.ToLower(filepath.Ext(header.Filename))
		allowed := map[string]bool{".jpg": true, ".jpeg": true, ".png": true, ".webp": true}
		if !allowed[ext] {
			c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": "Profile image must be JPG, PNG, or WebP"})
			return
		}
		if header.Size > 2<<20 {
			c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": "Profile image must be under 2 MB"})
			return
		}

		fileBytes, readErr := io.ReadAll(file)
		if readErr != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"success": false, "error": "Failed to read image"})
			return
		}

		filename := fmt.Sprintf("%s_%s%s", userID, uuid.New().String(), ext)
		url, saveErr := saveProfileImageLocally(fileBytes, filename)
		if saveErr != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"success": false, "error": "Failed to save profile image"})
			return
		}
		profileImageURL = &url
	}

	updateNamePhone(c, userID, name, phone, profileImageURL, removeImage)
}

// updateNamePhone does the DB update and returns the updated user JSON.
//
// The image has three cases, not two: a new URL replaces it, removeImage
// clears it, and neither leaves whatever is already stored alone (so a plain
// name/phone edit never wipes the picture). A new upload wins over a
// simultaneous remove flag.
func updateNamePhone(c *gin.Context, userID, name, phone string, profileImageURL *string, removeImage bool) {
	// Whatever we stop pointing at should not linger on disk.
	if profileImageURL != nil || removeImage {
		var old *string
		db().QueryRow(context.Background(),
			`SELECT profile_image_url FROM users WHERE id = $1`, userID).Scan(&old)
		if old != nil {
			defer deleteProfileImageFile(*old)
		}
	}

	var err error
	switch {
	case profileImageURL != nil:
		_, err = db().Exec(context.Background(), `
			UPDATE users
			SET name = $1, phone = $2, profile_image_url = $3, updated_at = NOW()
			WHERE id = $4
		`, name, phone, *profileImageURL, userID)
	case removeImage:
		_, err = db().Exec(context.Background(), `
			UPDATE users
			SET name = $1, phone = $2, profile_image_url = NULL, updated_at = NOW()
			WHERE id = $3
		`, name, phone, userID)
	default:
		_, err = db().Exec(context.Background(), `
			UPDATE users
			SET name = $1, phone = $2, updated_at = NOW()
			WHERE id = $3
		`, name, phone, userID)
	}

	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "error": "Failed to update profile"})
		return
	}

	// Return fresh user record
	var passportURL, imgURL *string
	var passportStatus *string
	user := &models.User{}
	db().QueryRow(context.Background(), `
		SELECT id, name, email, role,
		       COALESCE(phone,''), COALESCE(nationality,''), COALESCE(country,''),
		       COALESCE(passport_no,''),
		       passport_url, passport_status, profile_image_url
		FROM users WHERE id = $1
	`, userID).Scan(
		&user.ID, &user.Name, &user.Email, &user.Role,
		&user.Phone, &user.Nationality, &user.Country,
		&user.PassportNo,
		&passportURL, &passportStatus, &imgURL,
	)

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "Profile updated successfully",
		"data": gin.H{
			"id":                user.ID,
			"name":              user.Name,
			"email":             user.Email,
			"role":              user.Role,
			"phone":             user.Phone,
			"nationality":       user.Nationality,
			"country":           user.Country,
			"passport_no":       user.PassportNo,
			"passport_url":      signedPassportURLPtr(passportURL),
			"passport_status":   passportStatus,
			"profile_image_url": imgURL,
		},
	})
}

// ForgotPassword — generates a 6-digit reset code and emails it. A clickable
// link doesn't work here: the app has no web page for it to land on (that's
// what previously showed "site can't be reached" on a phone) — so this
// mirrors the email-verification code flow instead.
func ForgotPassword(c *gin.Context) {
	var req ForgotPasswordRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": err.Error()})
		return
	}

	var userID, name string
	err := db().QueryRow(context.Background(),
		`SELECT id, name FROM users WHERE LOWER(email) = LOWER($1)`, req.Email,
	).Scan(&userID, &name)

	if err == nil {
		code, err := randomCode()
		if err == nil {
			expiresAt := time.Now().Add(1 * time.Hour)
			db().Exec(context.Background(), `
				INSERT INTO password_reset_tokens (id, user_id, token, expires_at)
				VALUES ($1, $2, $3, $4)
			`, uuid.New(), userID, code, expiresAt)

			if Mail != nil {
				go func() {
					if err := Mail.SendPasswordReset(req.Email, mailer.PasswordResetEmailData{
						GuestName: name,
						Code:      code,
					}); err != nil {
						fmt.Printf("Password reset email failed for %s: %v\n", req.Email, err)
					}
				}()
			}
		}
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "If that email is registered, you will receive a reset code shortly.",
	})
}

// ResetPassword — validates token and sets new password
func ResetPassword(c *gin.Context) {
	var req ResetPasswordRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": err.Error()})
		return
	}
	if msg := validatePasswordStrength(req.Password); msg != "" {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": msg})
		return
	}

	var tokenID, userID string
	var expiresAt time.Time
	var used bool

	// Codes are short (6 digits) and no longer globally unique — a stray
	// collision across two different users' codes is possible over the
	// table's lifetime, so pick the most recently issued match rather than
	// an arbitrary row.
	err := db().QueryRow(context.Background(), `
		SELECT id, user_id, expires_at, used
		FROM password_reset_tokens WHERE token = $1
		ORDER BY created_at DESC LIMIT 1
	`, req.Token).Scan(&tokenID, &userID, &expiresAt, &used)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": "Invalid or expired reset code"})
		return
	}
	if used {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": "Reset code already used"})
		return
	}
	if time.Now().After(expiresAt) {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": "Reset code has expired"})
		return
	}

	hash, err := bcrypt.GenerateFromPassword([]byte(req.Password), bcrypt.DefaultCost)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "error": "Failed to hash password"})
		return
	}

	db().Exec(context.Background(),
		`UPDATE users SET password_hash = $1, updated_at = NOW() WHERE id = $2`,
		string(hash), userID,
	)
	db().Exec(context.Background(),
		`UPDATE password_reset_tokens SET used = TRUE WHERE id = $1`, tokenID,
	)

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "Password updated successfully. Please log in with your new password.",
	})
}

// VerifyEmail — POST /api/v1/auth/verify-email (authenticated)
func VerifyEmail(c *gin.Context) {
	userID := c.GetString("user_id")

	var req VerifyEmailRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": err.Error()})
		return
	}

	var codeID string
	var expiresAt time.Time
	var used bool
	err := db().QueryRow(context.Background(), `
		SELECT id, expires_at, used FROM email_verification_codes
		WHERE user_id = $1 AND code = $2
		ORDER BY created_at DESC LIMIT 1
	`, userID, req.Code).Scan(&codeID, &expiresAt, &used)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": "Invalid verification code"})
		return
	}
	if used {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": "Code already used"})
		return
	}
	if time.Now().After(expiresAt) {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": "Code has expired, request a new one"})
		return
	}

	db().Exec(context.Background(),
		`UPDATE email_verification_codes SET used = TRUE WHERE id = $1`, codeID)
	db().Exec(context.Background(),
		`UPDATE users SET email_verified = TRUE, updated_at = NOW() WHERE id = $1`, userID)

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "Email verified successfully.",
	})
}

// ResendVerification — POST /api/v1/auth/resend-verification (authenticated)
func ResendVerification(c *gin.Context) {
	userID := c.GetString("user_id")

	var name, email string
	var verified bool
	err := db().QueryRow(context.Background(),
		`SELECT name, email, email_verified FROM users WHERE id = $1`, userID,
	).Scan(&name, &email, &verified)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"success": false, "error": "User not found"})
		return
	}
	if verified {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": "Email is already verified"})
		return
	}

	// Throttle to one send per 60s so a stuck "resend" button can't hammer SMTP.
	var lastSent time.Time
	err = db().QueryRow(context.Background(), `
		SELECT created_at FROM email_verification_codes
		WHERE user_id = $1 ORDER BY created_at DESC LIMIT 1
	`, userID).Scan(&lastSent)
	if err == nil && time.Since(lastSent) < 60*time.Second {
		c.JSON(http.StatusTooManyRequests, gin.H{
			"success": false,
			"error":   "Please wait a minute before requesting another code",
		})
		return
	}

	sendVerificationEmail(userID, name, email)

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "Verification code sent.",
	})
}

type UpdateEmailRequest struct {
	Email string `json:"email" binding:"required,email"`
}

// UpdateEmail — PATCH /api/v1/auth/update-email (authenticated)
//
// Lets a guest who mistyped their email at signup correct it before they've
// verified it — there's otherwise no way to fix a typo'd address short of
// abandoning the account, since the verification code was mailed to the
// wrong inbox. Deliberately refuses once the account is already verified:
// changing a *confirmed* address is a different, more sensitive operation
// (should re-verify the new address, notify the old one, etc.) that this
// endpoint doesn't attempt.
func UpdateEmail(c *gin.Context) {
	userID := c.GetString("user_id")

	var req UpdateEmailRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": "Enter a valid email address"})
		return
	}
	newEmail := strings.ToLower(strings.TrimSpace(req.Email))

	var name string
	var verified bool
	err := db().QueryRow(context.Background(),
		`SELECT name, email_verified FROM users WHERE id = $1`, userID,
	).Scan(&name, &verified)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"success": false, "error": "User not found"})
		return
	}
	if verified {
		c.JSON(http.StatusBadRequest, gin.H{
			"success": false,
			"error":   "Your email is already verified and can't be changed here",
		})
		return
	}

	var existingID string
	err = db().QueryRow(context.Background(),
		`SELECT id FROM users WHERE LOWER(email) = $1 AND id != $2`, newEmail, userID,
	).Scan(&existingID)
	if err == nil {
		c.JSON(http.StatusConflict, gin.H{"success": false, "error": "That email is already registered"})
		return
	}

	if _, err := db().Exec(context.Background(),
		`UPDATE users SET email = $1, updated_at = NOW() WHERE id = $2`, newEmail, userID,
	); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "error": "Failed to update email"})
		return
	}

	// The old address's codes are now for an email nobody will check —
	// clear them out and mail a fresh one to the corrected address.
	db().Exec(context.Background(),
		`DELETE FROM email_verification_codes WHERE user_id = $1`, userID)
	sendVerificationEmail(userID, name, newEmail)

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "Email updated. A new verification code has been sent.",
		"data":    gin.H{"email": newEmail},
	})
}
