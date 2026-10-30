package admin

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/kumbh/capsule-booking/internal/config"
	"github.com/kumbh/capsule-booking/internal/database"
	"github.com/kumbh/capsule-booking/internal/mailer"
	"github.com/kumbh/capsule-booking/internal/models"
	"github.com/kumbh/capsule-booking/internal/stay"
)

// ListTentCheckinQRs returns the check-in QR for every active tent, ready to print.
func ListTentCheckinQRs(c *gin.Context) {
	rows, err := database.Pool.Query(c.Request.Context(),
		`SELECT id::text, tent_number, COALESCE(location, '') FROM tents WHERE is_active = TRUE ORDER BY tent_number`)
	if err != nil {
		c.JSON(http.StatusInternalServerError, models.APIResponse{Error: "failed to load tents"})
		return
	}
	defer rows.Close()

	out := []gin.H{}
	for rows.Next() {
		var id, number, location string
		if err := rows.Scan(&id, &number, &location); err != nil {
			continue
		}
		content := stay.TentCheckinContent(config.App.JWTSecret, id)
		out = append(out, gin.H{
			"tent_id":     id,
			"tent_number": number,
			"location":    location,
			"qr_image":    mailer.QRDataURI(content),
		})
	}
	c.JSON(http.StatusOK, models.APIResponse{Success: true, Data: out})
}
