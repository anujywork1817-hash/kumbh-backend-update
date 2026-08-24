package admin

import (
	"context"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/kumbh/capsule-booking/internal/database"
	"github.com/kumbh/capsule-booking/internal/models"
)

var supportedCurrencies = []string{"USD", "EUR", "GBP", "AED"}
var validCurrency = map[string]bool{"USD": true, "EUR": true, "GBP": true, "AED": true}

// GetExchangeRates godoc
// @Summary Current (latest) INR rate for each supported currency
// @Tags admin
// @Security BearerAuth
// @Router /admin/finance/exchange-rates [get]
func GetExchangeRates(c *gin.Context) {
	ctx := context.Background()
	rates := []gin.H{}
	for _, cur := range supportedCurrencies {
		var rate float64
		var updatedAt string
		err := database.Pool.QueryRow(ctx, `
			SELECT rate_to_inr, created_at::text FROM exchange_rates
			WHERE currency = $1 ORDER BY created_at DESC LIMIT 1
		`, cur).Scan(&rate, &updatedAt)
		if err != nil {
			continue
		}
		rates = append(rates, gin.H{"currency": cur, "rate_to_inr": rate, "updated_at": updatedAt})
	}
	c.JSON(http.StatusOK, models.APIResponse{Success: true, Data: rates})
}

// SetExchangeRate godoc
// @Summary Record a new rate for a currency — appended, never overwrites
// history (see migration 017), so past bookings' frozen rates are untouched.
// @Tags admin
// @Security BearerAuth
// @Router /admin/finance/exchange-rates [post]
func SetExchangeRate(c *gin.Context) {
	adminID := c.GetString("user_id")

	var req struct {
		Currency  string  `json:"currency" binding:"required"`
		RateToINR float64 `json:"rate_to_inr" binding:"required"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, models.APIResponse{Error: err.Error()})
		return
	}
	req.Currency = strings.ToUpper(strings.TrimSpace(req.Currency))
	if !validCurrency[req.Currency] {
		c.JSON(http.StatusBadRequest, models.APIResponse{Error: "Unsupported currency — use USD, EUR, GBP or AED"})
		return
	}
	if req.RateToINR <= 0 {
		c.JSON(http.StatusBadRequest, models.APIResponse{Error: "rate_to_inr must be positive"})
		return
	}

	_, err := database.Pool.Exec(context.Background(), `
		INSERT INTO exchange_rates (currency, rate_to_inr, updated_by, created_at)
		VALUES ($1, $2, $3, NOW())
	`, req.Currency, req.RateToINR, adminID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, models.APIResponse{Error: "Failed to save exchange rate"})
		return
	}

	c.JSON(http.StatusOK, models.APIResponse{Success: true, Message: "Exchange rate updated"})
}

// GetFXReport godoc
// @Summary Foreign Exchange Gain/Loss — booked rate vs. settlement rate,
// per foreign-currency booking. Informational: the guest is always actually
// charged INR, so this does not reflect real cash exposure — it shows how
// the quoted price would have differed had the guest paid at settlement
// rather than booking time.
// @Tags admin
// @Security BearerAuth
// @Router /admin/finance/fx-report [get]
func GetFXReport(c *gin.Context) {
	ctx := context.Background()

	rows, err := database.Pool.Query(ctx, `
		SELECT b.booking_ref, b.display_currency, b.total_amount,
		       b.exchange_rate, b.foreign_amount,
		       b.settlement_exchange_rate, b.settlement_foreign_amount,
		       b.created_at, u.name
		FROM bookings b
		JOIN users u ON u.id = b.user_id
		WHERE b.display_currency <> 'INR' AND b.foreign_amount IS NOT NULL
		ORDER BY b.created_at DESC
	`)
	if err != nil {
		c.JSON(http.StatusInternalServerError, models.APIResponse{Error: "Failed to load FX report"})
		return
	}
	defer rows.Close()

	report := []gin.H{}
	for rows.Next() {
		var bookingRef, currency, guestName string
		var totalAmount, bookedRate, foreignAmount float64
		var settlementRate, settlementForeign *float64
		var createdAt interface{}
		if err := rows.Scan(&bookingRef, &currency, &totalAmount, &bookedRate, &foreignAmount,
			&settlementRate, &settlementForeign, &createdAt, &guestName); err != nil {
			continue
		}

		row := gin.H{
			"booking_ref":    bookingRef,
			"guest_name":     guestName,
			"currency":       currency,
			"total_amount":   totalAmount,
			"booked_rate":    bookedRate,
			"foreign_amount": foreignAmount,
			"created_at":     createdAt,
			"settled":        settlementRate != nil,
		}
		if settlementRate != nil {
			// In INR terms: how much more (or less) the guest's foreign-currency
			// price would be worth today, converted back at the settlement rate,
			// versus what it was worth at the rate they were originally quoted.
			fxGainLoss := (*settlementRate - bookedRate) * foreignAmount
			row["settlement_rate"] = *settlementRate
			row["settlement_foreign_amount"] = *settlementForeign
			row["fx_gain_loss"] = fxGainLoss
		}
		report = append(report, row)
	}

	c.JSON(http.StatusOK, models.APIResponse{Success: true, Data: report})
}
