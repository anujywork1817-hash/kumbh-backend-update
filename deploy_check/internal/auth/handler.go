package auth

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"  
	"mime/multipart"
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
	"golang.org/x/crypto/bcrypt"
)

// Mail is set from main.go so auth handler can send password reset emails
var Mail *mailer.Mailer

// ── Helpers ───────────────────────────────────────────────────────────────

func db() *pgxpool.Pool { return database.Pool }

func randomToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

func sha1Hex(s string) string {
	h := sha1.New()
	h.Write([]byte(s))
	return hex.EncodeToString(h.Sum(nil))
}

// ── Cloudinary upload ─────────────────────────────────────────────────────

func uploadToCloudinary(fileBytes []byte, filename string) (string, error) {
	cloudName := os.Getenv("CLOUDINARY_CLOUD_NAME")
	apiKey    := os.Getenv("CLOUDINARY_API_KEY")
	apiSecret := os.Getenv("CLOUDINARY_API_SECRET")

	if cloudName == "" || apiKey == "" || apiSecret == "" {
		return "", fmt.Errorf("cloudinary credentials not configured")
	}

	uploadURL := fmt.Sprintf("https://api.cloudinary.com/v1_1/%s/image/upload", cloudName)
	timestamp  := fmt.Sprintf("%d", time.Now().Unix())

	// Signature: SHA1 of "folder=kumbh_profiles&timestamp=<ts><secret>"
	sigStr := fmt.Sprintf("folder=kumbh_profiles&timestamp=%s%s", timestamp, apiSecret)
	sig    := sha1Hex(sigStr)

	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)

	fw, err := w.CreateFormFile("file", filename)
	if err != nil {
		return "", err
	}
	if _, err := fw.Write(fileBytes); err != nil {
		return "", err
	}

	_ = w.WriteField("folder",    "kumbh_profiles")
	_ = w.WriteField("api_key",   apiKey)
	_ = w.WriteField("timestamp", timestamp)
	_ = w.WriteField("signature", sig)
	w.Close()

	req, err := http.NewRequest("POST", uploadURL, &buf)
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", w.FormDataContentType())

	client := &http.Client{Timeout: 30 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(resp.Body)

	var result struct {
		SecureURL string `json:"secure_url"`
		Error     *struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(body, &result); err != nil {
		return "", fmt.Errorf("cloudinary parse error: %s", string(body))
	}
	if result.Error != nil {
		return "", fmt.Errorf("cloudinary error: %s", result.Error.Message)
	}
	if result.SecureURL == "" {
		return "", fmt.Errorf("cloudinary returned empty URL: %s", string(body))
	}

	return result.SecureURL, nil
}

// ── Request structs ───────────────────────────────────────────────────────

type ForgotPasswordRequest struct {
	Email string `json:"email" binding:"required,email"`
}

type ResetPasswordRequest struct {
	Token    string `json:"token"    binding:"required"`
	Password string `json:"password" binding:"required,min=6"`
}

// ── Handlers ──────────────────────────────────────────────────────────────

func Register(c *gin.Context) {
	var req models.RegisterRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": err.Error()})
		return
	}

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

	c.JSON(http.StatusCreated, gin.H{
		"success": true,
		"message": "Registration successful",
		"data": gin.H{
			"access_token":  access,
			"refresh_token": refresh,
			"user": gin.H{
				"id":    user.ID,
				"name":  user.Name,
				"email": user.Email,
				"role":  user.Role,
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
	user := &models.User{}
	err := db().QueryRow(context.Background(),
		`SELECT id, name, email, role, password_hash FROM users WHERE email = $1`, req.Email,
	).Scan(&user.ID, &user.Name, &user.Email, &user.Role, &passwordHash)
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
				"id":    user.ID,
				"name":  user.Name,
				"email": user.Email,
				"role":  user.Role,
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
	user := &models.User{}
	err := db().QueryRow(context.Background(), `
		SELECT id, name, email, role,
		       COALESCE(phone,''), COALESCE(nationality,''), COALESCE(country,''),
		       COALESCE(passport_no,''),
		       passport_url, passport_status, profile_image_url
		FROM users WHERE id = $1
	`, userID).Scan(
		&user.ID, &user.Name, &user.Email, &user.Role,
		&user.Phone, &user.Nationality, &user.Country,
		&user.PassportNo,
		&passportURL, &passportStatus, &profileImageURL,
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
			"passport_url":      passportURL,
			"passport_status":   passportStatus,
			"profile_image_url": profileImageURL,
		},
	})
}

// UpdateProfile — PATCH /api/v1/auth/profile
func UpdateProfile(c *gin.Context) {
	userID := c.GetString("user_id")

	// Try multipart first (with image), fall back to JSON (text only)
	if err := c.Request.ParseMultipartForm(5 << 20); err != nil {
		var req struct {
			Name  string `json:"name"`
			Phone string `json:"phone"`
		}
		if jsonErr := c.ShouldBindJSON(&req); jsonErr != nil {
			c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": "Invalid request"})
			return
		}
		updateNamePhone(c, userID, req.Name, req.Phone, nil)
		return
	}

	name  := strings.TrimSpace(c.PostForm("name"))
	phone := strings.TrimSpace(c.PostForm("phone"))

	if name == "" {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": "Name is required"})
		return
	}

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
		url, uploadErr := uploadToCloudinary(fileBytes, filename)
		if uploadErr != nil {
			fmt.Printf("Cloudinary upload error: %v\n", uploadErr)
			// Continue without image — don't fail the whole request
		} else {
			profileImageURL = &url
		}
	}

	updateNamePhone(c, userID, name, phone, profileImageURL)
}

// updateNamePhone does the DB update and returns the updated user JSON.
func updateNamePhone(c *gin.Context, userID, name, phone string, profileImageURL *string) {
	var err error
	if profileImageURL != nil {
		_, err = db().Exec(context.Background(), `
			UPDATE users
			SET name = $1, phone = $2, profile_image_url = $3, updated_at = NOW()
			WHERE id = $4
		`, name, phone, *profileImageURL, userID)
	} else {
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
			"passport_url":      passportURL,
			"passport_status":   passportStatus,
			"profile_image_url": imgURL,
		},
	})
}

// ForgotPassword — generates reset token and sends email
func ForgotPassword(c *gin.Context) {
	var req ForgotPasswordRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": err.Error()})
		return
	}

	var userID, name string
	err := db().QueryRow(context.Background(),
		`SELECT id, name FROM users WHERE email = $1`, req.Email,
	).Scan(&userID, &name)

	if err == nil {
		token, err := randomToken()
		if err == nil {
			expiresAt := time.Now().Add(1 * time.Hour)
			db().Exec(context.Background(), `
				INSERT INTO password_reset_tokens (id, user_id, token, expires_at)
				VALUES ($1, $2, $3, $4)
			`, uuid.New(), userID, token, expiresAt)

			appURL := os.Getenv("APP_URL")
			if appURL == "" {
				appURL = "http://localhost:8082"
			}
			resetURL := fmt.Sprintf("%s/reset-password?token=%s", appURL, token)

			if Mail != nil {
				go func() {
					if err := Mail.SendPasswordReset(req.Email, mailer.PasswordResetEmailData{
						GuestName: name,
						ResetURL:  resetURL,
					}); err != nil {
						fmt.Printf("Password reset email failed for %s: %v\n", req.Email, err)
					}
				}()
			}
		}
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"message": "If that email is registered, you will receive a reset link shortly.",
	})
}

// ResetPassword — validates token and sets new password
func ResetPassword(c *gin.Context) {
	var req ResetPasswordRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": err.Error()})
		return
	}

	var tokenID, userID string
	var expiresAt time.Time
	var used bool

	err := db().QueryRow(context.Background(), `
		SELECT id, user_id, expires_at, used
		FROM password_reset_tokens WHERE token = $1
	`, req.Token).Scan(&tokenID, &userID, &expiresAt, &used)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": "Invalid or expired reset token"})
		return
	}
	if used {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": "Reset token already used"})
		return
	}
	if time.Now().After(expiresAt) {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": "Reset token has expired"})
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