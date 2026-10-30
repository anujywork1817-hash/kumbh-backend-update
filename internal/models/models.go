package models

import (
	"time"
)

// ─── User ────────────────────────────────────────────────────────────────────

type UserRole string

const (
	RoleGuest UserRole = "guest"
	RoleAdmin UserRole = "admin"
)

type User struct {
	ID           string    `json:"id" db:"id"`
	Name         string    `json:"name" db:"name"`
	Email        string    `json:"email" db:"email"`
	Phone        string    `json:"phone" db:"phone"`
	PasswordHash string    `json:"-" db:"password_hash"`
	Role         UserRole  `json:"role" db:"role"`
	Nationality  string    `json:"nationality" db:"nationality"`
	PassportNo   *string   `json:"passport_no,omitempty" db:"passport_no"`
	Country      string    `json:"country" db:"country"`
	IsVerified   bool      `json:"is_verified" db:"is_verified"`
	CreatedAt    time.Time `json:"created_at" db:"created_at"`
	UpdatedAt    time.Time `json:"updated_at" db:"updated_at"`
}

// ─── Capsule Tent ─────────────────────────────────────────────────────────────

type TentType string

const (
	TentTypeRegular TentType = "regular"
	TentTypePremium TentType = "premium"
	TentTypeDeluxe  TentType = "deluxe"
)

type Tent struct {
	ID          string   `json:"id" db:"id"`
	TentNumber  string   `json:"tent_number" db:"tent_number"`
	Type        TentType `json:"type" db:"type"`
	Capacity    int      `json:"capacity" db:"capacity"`
	PricePerDay float64  `json:"price_per_day" db:"price_per_day"`
	Location    string   `json:"location" db:"location"` // e.g., Zone A, Zone B
	Amenities   []string `json:"amenities" db:"amenities"`
	IsActive    bool     `json:"is_active" db:"is_active"`
	ImageURLs   []string `json:"image_urls" db:"image_urls"`
	Description string   `json:"description" db:"description"`
}

// ─── Booking ──────────────────────────────────────────────────────────────────

type BookingStatus string

const (
	BookingStatusPending   BookingStatus = "pending"
	BookingStatusConfirmed BookingStatus = "confirmed"
	BookingStatusCancelled BookingStatus = "cancelled"
	BookingStatusCompleted BookingStatus = "completed"
)

type Booking struct {
	ID             string        `json:"id" db:"id"`
	BookingRef     string        `json:"booking_ref" db:"booking_ref"` // e.g., KMB-2025-00001
	UserID         string        `json:"user_id" db:"user_id"`
	TentID         string        `json:"tent_id" db:"tent_id"`
	CheckInDate    time.Time     `json:"check_in_date" db:"check_in_date"`
	CheckOutDate   time.Time     `json:"check_out_date" db:"check_out_date"`
	Nights         int           `json:"nights" db:"nights"`
	Guests         int           `json:"guests" db:"guests"`
	TotalAmount    float64       `json:"total_amount" db:"total_amount"`
	Status         BookingStatus `json:"status" db:"status"`
	SpecialRequest string        `json:"special_request,omitempty" db:"special_request"`
	CreatedAt      time.Time     `json:"created_at" db:"created_at"`
	UpdatedAt      time.Time     `json:"updated_at" db:"updated_at"`

	// Joined
	User *User `json:"user,omitempty"`
	Tent *Tent `json:"tent,omitempty"`
}

// ─── Payment ──────────────────────────────────────────────────────────────────

type PaymentStatus string

const (
	PaymentStatusPending  PaymentStatus = "pending"
	PaymentStatusSuccess  PaymentStatus = "success"
	PaymentStatusFailed   PaymentStatus = "failed"
	PaymentStatusRefunded PaymentStatus = "refunded"
)

type Payment struct {
	ID                string        `json:"id" db:"id"`
	BookingID         string        `json:"booking_id" db:"booking_id"`
	UserID            string        `json:"user_id" db:"user_id"`
	RazorpayOrderID   string        `json:"razorpay_order_id" db:"razorpay_order_id"`
	RazorpayPaymentID string        `json:"razorpay_payment_id,omitempty" db:"razorpay_payment_id"`
	RazorpaySignature string        `json:"razorpay_signature,omitempty" db:"razorpay_signature"`
	Amount            float64       `json:"amount" db:"amount"`
	Currency          string        `json:"currency" db:"currency"` // INR / USD
	Status            PaymentStatus `json:"status" db:"status"`
	CreatedAt         time.Time     `json:"created_at" db:"created_at"`
	UpdatedAt         time.Time     `json:"updated_at" db:"updated_at"`
}

// ─── Refund ───────────────────────────────────────────────────────────────────

type RefundStatus string

const (
	RefundStatusPending   RefundStatus = "pending"
	RefundStatusProcessed RefundStatus = "processed"
	RefundStatusFailed    RefundStatus = "failed"
)

type Refund struct {
	ID                string  `json:"id" db:"id"`
	BookingID         string  `json:"booking_id" db:"booking_id"`
	PaymentID         string  `json:"payment_id" db:"payment_id"`
	UserID            string  `json:"user_id" db:"user_id"`
	RazorpayPaymentID string  `json:"razorpay_payment_id" db:"razorpay_payment_id"`
	RazorpayRefundID  string  `json:"razorpay_refund_id,omitempty" db:"razorpay_refund_id"`
	Amount            float64 `json:"amount" db:"amount"`
	OriginalAmount    float64 `json:"original_amount" db:"original_amount"`
	CancellationFee   float64 `json:"cancellation_fee" db:"cancellation_fee"`
	RefundPercent     float64 `json:"refund_percent" db:"refund_percent"`
	Currency          string  `json:"currency" db:"currency"`

	Status RefundStatus `json:"status" db:"status"`
	Speed  string       `json:"speed" db:"speed"`

	PolicyLabel   string `json:"policy_label,omitempty" db:"policy_label"`
	Reason        string `json:"reason,omitempty" db:"reason"`
	FailureReason string `json:"failure_reason,omitempty" db:"failure_reason"`

	ExpectedDaysMin        int        `json:"expected_days_min" db:"expected_days_min"`
	ExpectedDaysMax        int        `json:"expected_days_max" db:"expected_days_max"`
	ExpectedCompletionDate *time.Time `json:"expected_completion_date,omitempty" db:"expected_completion_date"`

	ProcessedAt *time.Time `json:"processed_at,omitempty" db:"processed_at"`
	CreatedAt   time.Time  `json:"created_at" db:"created_at"`
	UpdatedAt   time.Time  `json:"updated_at" db:"updated_at"`
}

// CancelBookingRequest is the optional body sent when cancelling a booking.
type CancelBookingRequest struct {
	Reason string `json:"reason"`
}

// ─── Availability ─────────────────────────────────────────────────────────────

type TentAvailability struct {
	TentID      string    `json:"tent_id"`
	Date        time.Time `json:"date"`
	IsAvailable bool      `json:"is_available"`
}

// ─── Request / Response DTOs ──────────────────────────────────────────────────

type RegisterRequest struct {
	Name        string `json:"name" binding:"required,min=2"`
	Email       string `json:"email" binding:"required,email"`
	Phone       string `json:"phone" binding:"required"`
	Password    string `json:"password" binding:"required,min=8"`
	Nationality string `json:"nationality" binding:"required"`
	PassportNo  string `json:"passport_no"`
	Country     string `json:"country" binding:"required"`
}

type LoginRequest struct {
	Email    string `json:"email" binding:"required,email"`
	Password string `json:"password" binding:"required"`
}

type AuthResponse struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	User         *User  `json:"user"`
}

type CreateBookingRequest struct {
	TentID         string `json:"tent_id" binding:"required"`
	CheckInDate    string `json:"check_in_date" binding:"required"` // YYYY-MM-DD
	CheckOutDate   string `json:"check_out_date" binding:"required"`
	Guests         int    `json:"guests" binding:"required,min=1"`
	SpecialRequest string `json:"special_request"`
}

type VerifyPaymentRequest struct {
	RazorpayOrderID   string `json:"razorpay_order_id" binding:"required"`
	RazorpayPaymentID string `json:"razorpay_payment_id" binding:"required"`
	RazorpaySignature string `json:"razorpay_signature" binding:"required"`
}

type CreateTentRequest struct {
	TentNumber  string   `json:"tent_number" binding:"required"`
	Type        TentType `json:"type" binding:"required"`
	Capacity    int      `json:"capacity" binding:"required"`
	PricePerDay float64  `json:"price_per_day" binding:"required"`
	Location    string   `json:"location" binding:"required"`
	Amenities   []string `json:"amenities"`
	ImageURLs   []string `json:"image_urls"`
	Description string   `json:"description"`
}

type PaginationQuery struct {
	Page  int    `form:"page,default=1"`
	Limit int    `form:"limit,default=10"`
	Sort  string `form:"sort,default=created_at"`
	Order string `form:"order,default=desc"`
}

type PaginatedResponse struct {
	Data       interface{} `json:"data"`
	Total      int         `json:"total"`
	Page       int         `json:"page"`
	Limit      int         `json:"limit"`
	TotalPages int         `json:"total_pages"`
}

type AvailabilityQuery struct {
	CheckIn  string   `form:"check_in" binding:"required"`
	CheckOut string   `form:"check_out" binding:"required"`
	Type     TentType `form:"type"`
	Guests   int      `form:"guests,default=1"`
}

type APIResponse struct {
	Success bool        `json:"success"`
	Message string      `json:"message,omitempty"`
	Data    interface{} `json:"data,omitempty"`
	Error   string      `json:"error,omitempty"`
}
