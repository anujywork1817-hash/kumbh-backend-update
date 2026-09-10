package coupons

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Handler struct {
	db *pgxpool.Pool
}

func NewHandler(db *pgxpool.Pool) *Handler {
	return &Handler{db: db}
}

type Coupon struct {
	ID            string    `json:"id"`
	Code          string    `json:"code"`
	DiscountType  string    `json:"discount_type"`  // "percent" | "flat"
	DiscountValue float64   `json:"discount_value"`
	IsActive      bool      `json:"is_active"`
	ExpiresAt     *string   `json:"expires_at"` // YYYY-MM-DD
	MaxUses       *int      `json:"max_uses"`
	UsedCount     int       `json:"used_count"`
	CreatedAt     time.Time `json:"created_at"`
	UpdatedAt     time.Time `json:"updated_at"`
}

// ── Admin ────────────────────────────────────────────────────────────────
// Create/list/toggle/delete only, per what was actually asked for —
// redemption at checkout isn't wired up yet.

type createRequest struct {
	Code          string  `json:"code" binding:"required"`
	DiscountType  string  `json:"discount_type" binding:"required"`
	DiscountValue float64 `json:"discount_value" binding:"required"`
	ExpiresAt     *string `json:"expires_at"` // YYYY-MM-DD or omitted/null
	MaxUses       *int    `json:"max_uses"`
}

func (r *createRequest) validate() string {
	r.Code = strings.ToUpper(strings.TrimSpace(r.Code))
	if r.Code == "" {
		return "Code is required"
	}
	if r.DiscountType != "percent" && r.DiscountType != "flat" {
		return "Discount type must be 'percent' or 'flat'"
	}
	if r.DiscountValue <= 0 {
		return "Discount value must be greater than zero"
	}
	if r.DiscountType == "percent" && r.DiscountValue > 100 {
		return "A percent discount can't exceed 100"
	}
	if r.ExpiresAt != nil && *r.ExpiresAt != "" {
		if _, err := time.Parse("2006-01-02", *r.ExpiresAt); err != nil {
			return "Expiry date must be in YYYY-MM-DD format"
		}
	} else {
		r.ExpiresAt = nil
	}
	if r.MaxUses != nil && *r.MaxUses <= 0 {
		return "Max uses must be greater than zero, or left blank for unlimited"
	}
	return ""
}

func scanCoupon(row interface {
	Scan(dest ...any) error
}) (Coupon, error) {
	var c Coupon
	var expiresAt *time.Time
	err := row.Scan(&c.ID, &c.Code, &c.DiscountType, &c.DiscountValue, &c.IsActive,
		&expiresAt, &c.MaxUses, &c.UsedCount, &c.CreatedAt, &c.UpdatedAt)
	if err == nil && expiresAt != nil {
		s := expiresAt.Format("2006-01-02")
		c.ExpiresAt = &s
	}
	return c, err
}

// List — GET /api/v1/admin/coupons
func (h *Handler) List(c *gin.Context) {
	rows, err := h.db.Query(context.Background(), `
        SELECT id, code, discount_type, discount_value, is_active,
               expires_at, max_uses, used_count, created_at, updated_at
        FROM coupons ORDER BY created_at DESC
    `)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "error": "Failed to fetch coupons"})
		return
	}
	defer rows.Close()

	items := []Coupon{}
	for rows.Next() {
		coupon, err := scanCoupon(rows)
		if err != nil {
			continue
		}
		items = append(items, coupon)
	}

	c.JSON(http.StatusOK, gin.H{"success": true, "data": items})
}

// Create — POST /api/v1/admin/coupons
func (h *Handler) Create(c *gin.Context) {
	var req createRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": err.Error()})
		return
	}
	if problem := req.validate(); problem != "" {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "error": problem})
		return
	}

	row := h.db.QueryRow(context.Background(), `
        INSERT INTO coupons (id, code, discount_type, discount_value, expires_at, max_uses, created_at, updated_at)
        VALUES ($1, $2, $3, $4, $5, $6, NOW(), NOW())
        RETURNING id, code, discount_type, discount_value, is_active, expires_at, max_uses, used_count, created_at, updated_at
    `, uuid.New(), req.Code, req.DiscountType, req.DiscountValue, req.ExpiresAt, req.MaxUses)

	coupon, err := scanCoupon(row)
	if err != nil {
		if strings.Contains(err.Error(), "duplicate key") {
			c.JSON(http.StatusConflict, gin.H{"success": false, "error": "A coupon with this code already exists"})
			return
		}
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "error": "Failed to create coupon"})
		return
	}

	c.JSON(http.StatusCreated, gin.H{"success": true, "data": coupon})
}

// Toggle — PATCH /api/v1/admin/coupons/:id/toggle
func (h *Handler) Toggle(c *gin.Context) {
	id := c.Param("id")
	row := h.db.QueryRow(context.Background(), `
        UPDATE coupons SET is_active = NOT is_active, updated_at = NOW()
        WHERE id = $1
        RETURNING id, code, discount_type, discount_value, is_active, expires_at, max_uses, used_count, created_at, updated_at
    `, id)

	coupon, err := scanCoupon(row)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"success": false, "error": "Coupon not found"})
		return
	}

	c.JSON(http.StatusOK, gin.H{"success": true, "data": coupon})
}

// ── Public ───────────────────────────────────────────────────────────────

// Lookup finds an active, in-date, not-yet-exhausted coupon by code (case
// insensitive). Returns (Coupon, true) if it's currently redeemable, or
// (_, false) if it doesn't exist or fails any of those checks — callers
// don't need to distinguish why, just whether it can be applied right now.
func Lookup(db *pgxpool.Pool, code string) (Coupon, bool) {
	code = strings.ToUpper(strings.TrimSpace(code))
	if code == "" {
		return Coupon{}, false
	}
	row := db.QueryRow(context.Background(), `
        SELECT id, code, discount_type, discount_value, is_active,
               expires_at, max_uses, used_count, created_at, updated_at
        FROM coupons WHERE code = $1
    `, code)
	coupon, err := scanCoupon(row)
	if err != nil {
		return Coupon{}, false
	}
	if !coupon.IsActive {
		return Coupon{}, false
	}
	if coupon.ExpiresAt != nil {
		expires, err := time.Parse("2006-01-02", *coupon.ExpiresAt)
		if err == nil && time.Now().After(expires.Add(24*time.Hour)) {
			return Coupon{}, false
		}
	}
	if coupon.MaxUses != nil && coupon.UsedCount >= *coupon.MaxUses {
		return Coupon{}, false
	}
	return coupon, true
}

// Discount computes how much a coupon takes off a pre-tax amount — a flat
// coupon never discounts more than the amount itself (no negative totals).
func Discount(coupon Coupon, preTaxAmount float64) float64 {
	if coupon.DiscountType == "percent" {
		return preTaxAmount * coupon.DiscountValue / 100
	}
	if coupon.DiscountValue > preTaxAmount {
		return preTaxAmount
	}
	return coupon.DiscountValue
}

// MarkUsed increments a coupon's used_count by one — called once per
// checkout (not once per room/tent in a multi-room booking), inside the
// same transaction that creates the booking(s) it was applied to.
func MarkUsed(ctx context.Context, tx pgx.Tx, code string) {
	tx.Exec(ctx, `UPDATE coupons SET used_count = used_count + 1, updated_at = NOW() WHERE code = $1`,
		strings.ToUpper(strings.TrimSpace(code)))
}

// ListActive — GET /api/v1/coupons. Public: just the codes + discount a
// guest could try, for a "suggested codes" strip — never exposes used_count,
// max_uses, or anything else internal.
func (h *Handler) ListActive(c *gin.Context) {
	rows, err := h.db.Query(context.Background(), `
        SELECT code, discount_type, discount_value FROM coupons
        WHERE is_active = true
          AND (expires_at IS NULL OR expires_at >= CURRENT_DATE)
          AND (max_uses IS NULL OR used_count < max_uses)
        ORDER BY created_at DESC LIMIT 10
    `)
	if err != nil {
		c.JSON(http.StatusOK, gin.H{"success": true, "data": []gin.H{}})
		return
	}
	defer rows.Close()

	type publicCoupon struct {
		Code          string  `json:"code"`
		DiscountType  string  `json:"discount_type"`
		DiscountValue float64 `json:"discount_value"`
	}
	items := []publicCoupon{}
	for rows.Next() {
		var p publicCoupon
		if rows.Scan(&p.Code, &p.DiscountType, &p.DiscountValue) == nil {
			items = append(items, p)
		}
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": items})
}

// Validate — GET /api/v1/coupons/validate?code=X. Public: a guest checks a
// code before it's applied to a real booking. Doesn't reserve or consume a
// use — that only happens once the booking it's attached to is created.
func (h *Handler) Validate(c *gin.Context) {
	code := c.Query("code")
	coupon, ok := Lookup(h.db, code)
	if !ok {
		c.JSON(http.StatusOK, gin.H{"success": true, "data": gin.H{
			"valid": false, "message": "This coupon code isn't valid or has expired",
		}})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "data": gin.H{
		"valid":          true,
		"code":           coupon.Code,
		"discount_type":  coupon.DiscountType,
		"discount_value": coupon.DiscountValue,
		"message": func() string {
			if coupon.DiscountType == "percent" {
				return fmt.Sprintf("%.0f%% off applied!", coupon.DiscountValue)
			}
			return fmt.Sprintf("₹%.0f off applied!", coupon.DiscountValue)
		}(),
	}})
}

// Delete — DELETE /api/v1/admin/coupons/:id
func (h *Handler) Delete(c *gin.Context) {
	id := c.Param("id")
	tag, err := h.db.Exec(context.Background(), `DELETE FROM coupons WHERE id = $1`, id)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "error": "Failed to delete coupon"})
		return
	}
	if tag.RowsAffected() == 0 {
		c.JSON(http.StatusNotFound, gin.H{"success": false, "error": "Coupon not found"})
		return
	}

	c.JSON(http.StatusOK, gin.H{"success": true, "message": "Coupon deleted"})
}
