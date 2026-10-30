package admin

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/kumbh/capsule-booking/internal/database"
	"github.com/kumbh/capsule-booking/internal/models"
	"github.com/kumbh/capsule-booking/internal/notify"
	"github.com/kumbh/capsule-booking/internal/refund"
	"github.com/kumbh/capsule-booking/internal/upload"
)

// Refunds is injected from main so an admin-side cancellation returns the
// guest's money instead of silently stranding it.
var Refunds *refund.Service

// signedPassportURLPtr signs whatever's in the passport_url column (see
// upload.SignedPassportURL) so the admin console never receives — and thus
// can never leak in a log, a screenshot, or a shared link — the old
// permanent, unauthenticated /uploads/passports/... path.
func signedPassportURLPtr(raw *string) *string {
	if raw == nil || *raw == "" {
		return nil
	}
	signed := upload.SignedPassportURL(*raw)
	return &signed
}

// ─── Dashboard ────────────────────────────────────────────────────────────────

// GetDashboard godoc
// @Summary Admin dashboard stats
// @Tags admin
// @Security BearerAuth
// @Router /admin/dashboard [get]
func GetDashboard(c *gin.Context) {
	ctx := context.Background()

	var stats struct {
		TotalTents        int     `json:"total_tents"`
		ActiveTents       int     `json:"active_tents"`
		TotalBookings     int     `json:"total_bookings"`
		PendingBookings   int     `json:"pending_bookings"`
		ConfirmedBookings int     `json:"confirmed_bookings"`
		CancelledBookings int     `json:"cancelled_bookings"`
		CompletedBookings int     `json:"completed_bookings"`
		TotalRevenue      float64 `json:"total_revenue"`
		TotalGuests       int     `json:"total_guests"`
		TodayCheckIns     int     `json:"today_check_ins"`
		TodayCheckOuts    int     `json:"today_check_outs"`
		CurrentlyStaying  int     `json:"currently_staying"`
		OccupiedTents     int     `json:"occupied_tents"`
		OccupancyRate     float64 `json:"occupancy_rate"`
		TotalRefunded     float64 `json:"total_refunded"`
		PendingRefunds    int     `json:"pending_refunds"`
		FailedRefunds     int     `json:"failed_refunds"`
		PendingPassports  int     `json:"pending_passports"`
	}

	database.Pool.QueryRow(ctx, `SELECT COUNT(*), COUNT(*) FILTER (WHERE is_active) FROM tents`).
		Scan(&stats.TotalTents, &stats.ActiveTents)

	// Revenue counts money actually earned — confirmed plus completed stays.
	database.Pool.QueryRow(ctx, `
		SELECT
			COUNT(*),
			COUNT(*) FILTER (WHERE status='pending'),
			COUNT(*) FILTER (WHERE status='confirmed'),
			COUNT(*) FILTER (WHERE status='cancelled'),
			COUNT(*) FILTER (WHERE status='completed'),
			COALESCE(SUM(total_amount) FILTER (WHERE status IN ('confirmed','completed')), 0),
			COALESCE(SUM(guests) FILTER (WHERE status IN ('confirmed','completed')), 0)
		FROM bookings`).
		Scan(&stats.TotalBookings, &stats.PendingBookings, &stats.ConfirmedBookings,
			&stats.CancelledBookings, &stats.CompletedBookings,
			&stats.TotalRevenue, &stats.TotalGuests)

	today := time.Now().Format("2006-01-02")
	database.Pool.QueryRow(ctx,
		`SELECT COUNT(*) FROM bookings WHERE check_in_date::date = $1 AND status='confirmed'`, today).
		Scan(&stats.TodayCheckIns)
	database.Pool.QueryRow(ctx,
		`SELECT COUNT(*) FROM bookings WHERE check_out_date::date = $1 AND status IN ('confirmed','completed')`, today).
		Scan(&stats.TodayCheckOuts)

	// In-house right now: checked in and not yet checked out.
	database.Pool.QueryRow(ctx,
		`SELECT COUNT(*) FROM bookings WHERE checked_in_at IS NOT NULL AND checked_out_at IS NULL`).
		Scan(&stats.CurrentlyStaying)

	// Occupancy: distinct tents with a confirmed stay spanning today.
	database.Pool.QueryRow(ctx, `
		SELECT COUNT(DISTINCT tent_id) FROM bookings
		WHERE status IN ('confirmed','completed')
		  AND check_in_date <= $1::date AND check_out_date > $1::date`, today).
		Scan(&stats.OccupiedTents)
	if stats.ActiveTents > 0 {
		stats.OccupancyRate = float64(stats.OccupiedTents) / float64(stats.ActiveTents) * 100
	}

	database.Pool.QueryRow(ctx, `
		SELECT COALESCE(SUM(amount) FILTER (WHERE status='processed'), 0),
		       COUNT(*) FILTER (WHERE status='pending'),
		       COUNT(*) FILTER (WHERE status='failed')
		FROM refunds`).
		Scan(&stats.TotalRefunded, &stats.PendingRefunds, &stats.FailedRefunds)

	database.Pool.QueryRow(ctx,
		`SELECT COUNT(*) FROM users WHERE passport_status = 'uploaded'`).
		Scan(&stats.PendingPassports)

	// Revenue by month (last 6 months)
	type MonthRevenue struct {
		Month   string  `json:"month"`
		Revenue float64 `json:"revenue"`
	}
	monthly := []MonthRevenue{}
	if rows, err := database.Pool.Query(ctx, `
		SELECT TO_CHAR(created_at, 'YYYY-MM') AS month, COALESCE(SUM(total_amount), 0)
		FROM bookings
		WHERE status IN ('confirmed','completed') AND created_at >= NOW() - INTERVAL '6 months'
		GROUP BY month ORDER BY month`); err == nil {
		defer rows.Close()
		for rows.Next() {
			var m MonthRevenue
			if rows.Scan(&m.Month, &m.Revenue) == nil {
				monthly = append(monthly, m)
			}
		}
	}

	// Latest activity for the dashboard feed
	recent := []gin.H{}
	if rows, err := database.Pool.Query(ctx, `
		SELECT b.id, b.booking_ref, b.status, b.total_amount, b.created_at,
		       u.name, t.tent_number
		FROM bookings b
		JOIN users u ON u.id = b.user_id
		JOIN tents t ON t.id = b.tent_id
		ORDER BY b.created_at DESC LIMIT 8`); err == nil {
		defer rows.Close()
		for rows.Next() {
			var id, ref, status, guest, tent string
			var amount float64
			var created time.Time
			if rows.Scan(&id, &ref, &status, &amount, &created, &guest, &tent) == nil {
				recent = append(recent, gin.H{
					"id": id, "booking_ref": ref, "status": status,
					"total_amount": amount, "created_at": created,
					"guest": guest, "tent": tent,
				})
			}
		}
	}

	c.JSON(http.StatusOK, models.APIResponse{
		Success: true,
		Data: gin.H{
			"stats":           stats,
			"monthly_revenue": monthly,
			"recent_bookings": recent,
		},
	})
}

// ─── Tent Management ──────────────────────────────────────────────────────────

// ListTents godoc
// @Summary List all tents
// @Tags admin
// @Security BearerAuth
// @Router /admin/tents [get]
func ListTents(c *gin.Context) {
	ctx := context.Background()
	rows, err := database.Pool.Query(ctx,
		`SELECT id, tent_number, type, capacity, price_per_day, location, amenities, image_urls, description, is_active
		 FROM tents ORDER BY tent_number`)
	if err != nil {
		c.JSON(http.StatusInternalServerError, models.APIResponse{Error: "failed to fetch tents"})
		return
	}
	defer rows.Close()

	var tents []models.Tent
	for rows.Next() {
		var t models.Tent
		rows.Scan(&t.ID, &t.TentNumber, &t.Type, &t.Capacity, &t.PricePerDay,
			&t.Location, &t.Amenities, &t.ImageURLs, &t.Description, &t.IsActive)
		tents = append(tents, t)
	}
	c.JSON(http.StatusOK, models.APIResponse{Success: true, Data: tents})
}

// CreateTent godoc
// @Summary Create a new capsule tent
// @Tags admin
// @Security BearerAuth
// @Accept json
// @Param body body models.CreateTentRequest true "Tent details"
// @Router /admin/tents [post]
func CreateTent(c *gin.Context) {
	var req models.CreateTentRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, models.APIResponse{Error: err.Error()})
		return
	}
	ctx := context.Background()

	tent := models.Tent{
		ID: uuid.New().String(), TentNumber: req.TentNumber, Type: req.Type,
		Capacity: req.Capacity, PricePerDay: req.PricePerDay, Location: req.Location,
		Amenities: req.Amenities, ImageURLs: req.ImageURLs, Description: req.Description,
		IsActive: true,
	}

	_, err := database.Pool.Exec(ctx,
		`INSERT INTO tents (id,tent_number,type,capacity,price_per_day,location,amenities,image_urls,description,is_active)
		 VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`,
		tent.ID, tent.TentNumber, tent.Type, tent.Capacity, tent.PricePerDay,
		tent.Location, tent.Amenities, tent.ImageURLs, tent.Description, tent.IsActive,
	)
	if err != nil {
		c.JSON(http.StatusInternalServerError, models.APIResponse{Error: "failed to create tent: " + err.Error()})
		return
	}
	c.JSON(http.StatusCreated, models.APIResponse{Success: true, Data: tent})
}

// UpdateTent godoc
// @Summary Update tent details
// @Tags admin
// @Security BearerAuth
// @Param id path string true "Tent ID"
// @Router /admin/tents/{id} [put]
func UpdateTent(c *gin.Context) {
	id := c.Param("id")
	var req models.CreateTentRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, models.APIResponse{Error: err.Error()})
		return
	}
	ctx := context.Background()
	res, err := database.Pool.Exec(ctx,
		`UPDATE tents SET tent_number=$1, type=$2, capacity=$3, price_per_day=$4, location=$5,
		 amenities=$6, image_urls=$7, description=$8 WHERE id=$9`,
		req.TentNumber, req.Type, req.Capacity, req.PricePerDay, req.Location,
		req.Amenities, req.ImageURLs, req.Description, id,
	)
	if err != nil || res.RowsAffected() == 0 {
		c.JSON(http.StatusNotFound, models.APIResponse{Error: "tent not found or update failed"})
		return
	}
	c.JSON(http.StatusOK, models.APIResponse{Success: true, Message: "Tent updated"})
}

// ToggleTentStatus godoc
// @Summary Activate or deactivate a tent
// @Tags admin
// @Security BearerAuth
// @Param id path string true "Tent ID"
// @Router /admin/tents/{id}/toggle [patch]
func ToggleTentStatus(c *gin.Context) {
	id := c.Param("id")
	ctx := context.Background()
	res, err := database.Pool.Exec(ctx,
		`UPDATE tents SET is_active = NOT is_active WHERE id=$1`, id)
	if err != nil || res.RowsAffected() == 0 {
		c.JSON(http.StatusNotFound, models.APIResponse{Error: "tent not found"})
		return
	}
	c.JSON(http.StatusOK, models.APIResponse{Success: true, Message: "Tent status toggled"})
}

// DeleteTent godoc
// @Summary Delete a tent (only if no active bookings)
// @Tags admin
// @Security BearerAuth
// @Param id path string true "Tent ID"
// @Router /admin/tents/{id} [delete]
func DeleteTent(c *gin.Context) {
	id := c.Param("id")
	ctx := context.Background()

	var hasBookings bool
	database.Pool.QueryRow(ctx,
		`SELECT EXISTS(SELECT 1 FROM bookings WHERE tent_id=$1 AND status IN ('pending','confirmed'))`, id,
	).Scan(&hasBookings)
	if hasBookings {
		c.JSON(http.StatusConflict, models.APIResponse{Error: "cannot delete tent with active bookings"})
		return
	}

	database.Pool.Exec(ctx, `DELETE FROM tents WHERE id=$1`, id)
	c.JSON(http.StatusOK, models.APIResponse{Success: true, Message: "Tent deleted"})
}

// ─── Bookings Management ──────────────────────────────────────────────────────

// ListAllBookings godoc
// @Summary List all bookings with filters
// @Tags admin
// @Security BearerAuth
// @Router /admin/bookings [get]
func ListAllBookings(c *gin.Context) {
	ctx := context.Background()
	where, args := bookingFilters(c)

	// Total before paging, so the UI can render "page 2 of 7".
	var total int
	database.Pool.QueryRow(ctx, `
		SELECT COUNT(*)
		FROM bookings b
		JOIN users u ON u.id = b.user_id
		JOIN tents t ON t.id = b.tent_id`+where, args...).Scan(&total)

	page, limit := pageParams(c)
	offset := (page - 1) * limit

	args = append(args, limit, offset)
	query := `
		SELECT b.id, b.booking_ref, b.user_id, b.tent_id, b.check_in_date, b.check_out_date,
		       b.nights, b.guests, b.total_amount, b.status, b.created_at,
		       b.checked_in_at, b.checked_out_at,
		       u.name, u.email, u.nationality, u.country,
		       t.tent_number, t.type, t.location
		FROM bookings b
		JOIN users u ON u.id = b.user_id
		JOIN tents t ON t.id = b.tent_id` + where +
		fmt.Sprintf(" ORDER BY b.created_at DESC LIMIT $%d OFFSET $%d", len(args)-1, len(args))

	rows, err := database.Pool.Query(ctx, query, args...)
	if err != nil {
		c.JSON(http.StatusInternalServerError, models.APIResponse{Error: "failed to fetch bookings"})
		return
	}
	defer rows.Close()

	bookings := []gin.H{}
	for rows.Next() {
		var b models.Booking
		var userName, userEmail, userNationality, userCountry string
		var tentNumber, tentType, tentLocation string
		var checkedInAt, checkedOutAt *time.Time
		if err := rows.Scan(&b.ID, &b.BookingRef, &b.UserID, &b.TentID, &b.CheckInDate, &b.CheckOutDate,
			&b.Nights, &b.Guests, &b.TotalAmount, &b.Status, &b.CreatedAt,
			&checkedInAt, &checkedOutAt,
			&userName, &userEmail, &userNationality, &userCountry,
			&tentNumber, &tentType, &tentLocation); err != nil {
			continue
		}
		bookings = append(bookings, gin.H{
			"id": b.ID, "booking_ref": b.BookingRef, "check_in": b.CheckInDate,
			"check_out": b.CheckOutDate, "nights": b.Nights, "guests": b.Guests,
			"total_amount": b.TotalAmount, "status": b.Status, "created_at": b.CreatedAt,
			"checked_in_at": checkedInAt, "checked_out_at": checkedOutAt,
			"guest": gin.H{"id": b.UserID, "name": userName, "email": userEmail,
				"nationality": userNationality, "country": userCountry},
			"tent": gin.H{"id": b.TentID, "number": tentNumber, "type": tentType, "location": tentLocation},
		})
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data":    bookings,
		"meta":    paginationMeta(total, page, limit),
	})
}

// pageParams reads page/limit query params with safe bounds.
func pageParams(c *gin.Context) (int, int) {
	page, _ := strconv.Atoi(c.Query("page"))
	if page < 1 {
		page = 1
	}
	limit, _ := strconv.Atoi(c.Query("limit"))
	if limit < 1 || limit > 200 {
		limit = 25
	}
	return page, limit
}

func paginationMeta(total, page, limit int) gin.H {
	totalPages := (total + limit - 1) / limit
	if totalPages < 1 {
		totalPages = 1
	}
	return gin.H{
		"total": total, "page": page, "limit": limit, "total_pages": totalPages,
	}
}

// UpdateBookingStatus godoc
// @Summary Update booking status (admin override)
// @Tags admin
// @Security BearerAuth
// @Param id path string true "Booking ID"
// @Router /admin/bookings/{id}/status [patch]
func UpdateBookingStatus(c *gin.Context) {
	id := c.Param("id")
	var body struct {
		Status models.BookingStatus `json:"status" binding:"required"`
	}
	if err := c.ShouldBindJSON(&body); err != nil {
		c.JSON(http.StatusBadRequest, models.APIResponse{Error: err.Error()})
		return
	}
	ctx := context.Background()

	// Read the current state first — cancelling a paid booking must also
	// return the money, the same as when a guest cancels it themselves.
	var prevStatus, userID, bookingRef string
	var checkIn time.Time
	err := database.Pool.QueryRow(ctx,
		`SELECT status, user_id, booking_ref, check_in_date FROM bookings WHERE id=$1`, id,
	).Scan(&prevStatus, &userID, &bookingRef, &checkIn)
	if err != nil {
		c.JSON(http.StatusNotFound, models.APIResponse{Error: "booking not found"})
		return
	}

	cancelledAt := interface{}(nil)
	if body.Status == models.BookingStatusCancelled {
		cancelledAt = time.Now()
	}

	res, err := database.Pool.Exec(ctx,
		`UPDATE bookings SET status=$1, updated_at=$2,
		        cancelled_at = COALESCE(cancelled_at, $3)
		 WHERE id=$4`, body.Status, time.Now(), cancelledAt, id)
	if err != nil || res.RowsAffected() == 0 {
		c.JSON(http.StatusNotFound, models.APIResponse{Error: "booking not found"})
		return
	}

	resp := models.APIResponse{Success: true, Message: "Booking status updated"}

	isNewCancellation := body.Status == models.BookingStatusCancelled &&
		prevStatus != string(models.BookingStatusCancelled)

	if isNewCancellation && Refunds != nil {
		if rec, ok := issueAdminRefund(ctx, id, userID, checkIn); ok {
			resp.Message = "Booking cancelled and refund initiated"
			resp.Data = rec
			go Refunds.NotifyInitiated(context.Background(), userID, rec)
		} else {
			notify.SendToUser(database.Pool, userID,
				"Booking Cancelled",
				"Your booking "+bookingRef+" has been cancelled.",
				"booking",
			)
		}
	}

	c.JSON(http.StatusOK, resp)
}

// issueAdminRefund runs the standard refund flow for an admin-side
// cancellation. It reports false when there is nothing refundable.
func issueAdminRefund(ctx context.Context, bookingID, userID string, checkIn time.Time) (refund.Record, bool) {
	quote, pay, err := Refunds.QuoteBooking(ctx, bookingID, checkIn)
	if err != nil || pay == nil || !quote.Eligible {
		return refund.Record{}, false
	}

	tx, err := database.Pool.Begin(ctx)
	if err != nil {
		return refund.Record{}, false
	}
	defer tx.Rollback(ctx)

	refundID, err := Refunds.CreatePending(ctx, tx, userID, bookingID, pay, quote, "Cancelled by admin")
	if err != nil {
		return refund.Record{}, false
	}
	if err := tx.Commit(ctx); err != nil {
		return refund.Record{}, false
	}

	return Refunds.Submit(ctx, refundID), true
}

// ListAllUsers godoc
// @Summary List all registered guests
// @Tags admin
// @Security BearerAuth
// @Router /admin/users [get]
func ListAllUsers(c *gin.Context) {
	ctx := context.Background()

	clauses := []string{"role = 'guest'"}
	args := []interface{}{}

	if s := strings.TrimSpace(c.Query("search")); s != "" {
		args = append(args, "%"+strings.ToLower(s)+"%")
		n := len(args)
		clauses = append(clauses, fmt.Sprintf(
			"(LOWER(name) LIKE $%d OR LOWER(email) LIKE $%d OR phone LIKE $%d)", n, n, n))
	}
	if ps := c.Query("passport_status"); ps != "" {
		args = append(args, ps)
		clauses = append(clauses, fmt.Sprintf("COALESCE(passport_status,'none') = $%d", len(args)))
	}
	where := " WHERE " + strings.Join(clauses, " AND ")

	var total int
	database.Pool.QueryRow(ctx, `SELECT COUNT(*) FROM users`+where, args...).Scan(&total)

	page, limit := pageParams(c)
	args = append(args, limit, (page-1)*limit)

	rows, err := database.Pool.Query(ctx, `
		SELECT u.id, u.name, u.email, u.phone, u.role, u.nationality, u.country,
		       u.is_verified, u.created_at,
		       COALESCE(u.passport_status, 'none'), u.passport_url,
		       u.passport_verified_at, COALESCE(u.passport_reject_note, ''),
		       (SELECT COUNT(*) FROM bookings b WHERE b.user_id = u.id),
		       COALESCE((SELECT SUM(b.total_amount) FROM bookings b
		                 WHERE b.user_id = u.id AND b.status IN ('confirmed','completed')), 0)
		FROM users u`+where+
		fmt.Sprintf(" ORDER BY u.created_at DESC LIMIT $%d OFFSET $%d", len(args)-1, len(args)),
		args...)
	if err != nil {
		c.JSON(http.StatusInternalServerError, models.APIResponse{Error: "failed to fetch users"})
		return
	}
	defer rows.Close()

	users := []gin.H{}
	for rows.Next() {
		var (
			id, name, email, phone, role, nationality, country string
			passportStatus, rejectNote                         string
			passportURL                                        *string
			verifiedAt                                         *time.Time
			isVerified                                         bool
			createdAt                                          time.Time
			bookingCount                                       int
			totalSpent                                         float64
		)
		if err := rows.Scan(&id, &name, &email, &phone, &role, &nationality, &country,
			&isVerified, &createdAt, &passportStatus, &passportURL, &verifiedAt, &rejectNote,
			&bookingCount, &totalSpent); err != nil {
			continue
		}
		users = append(users, gin.H{
			"id": id, "name": name, "email": email, "phone": phone, "role": role,
			"nationality": nationality, "country": country,
			"is_verified": isVerified, "created_at": createdAt,
			"passport_status": passportStatus, "passport_url": signedPassportURLPtr(passportURL),
			"passport_verified_at": verifiedAt, "passport_reject_note": rejectNote,
			"booking_count": bookingCount, "total_spent": totalSpent,
		})
	}

	c.JSON(http.StatusOK, gin.H{
		"success": true,
		"data":    users,
		"meta":    paginationMeta(total, page, limit),
	})
}
