package admin

import (
	"context"
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/kumbh/capsule-booking/internal/config"
	"github.com/kumbh/capsule-booking/internal/database"
	"github.com/kumbh/capsule-booking/internal/mailer"
	"github.com/kumbh/capsule-booking/internal/models"
	"github.com/kumbh/capsule-booking/internal/stay"
)

// GetTentCheckinQR returns the QR to print and fix at a tent.
func GetTentCheckinQR(c *gin.Context) {
	id := c.Param("id")
	var number string
	if err := database.Pool.QueryRow(context.Background(),
		`SELECT tent_number FROM tents WHERE id = $1`, id).Scan(&number); err != nil {
		c.JSON(http.StatusNotFound, models.APIResponse{Error: "tent not found"})
		return
	}
	content := stay.TentCheckinContent(config.App.JWTSecret, id)
	c.JSON(http.StatusOK, models.APIResponse{Success: true, Data: gin.H{
		"tent_id": id, "tent_number": number,
		"qr_content": content, "qr_image": mailer.QRDataURI(content),
	}})
}
