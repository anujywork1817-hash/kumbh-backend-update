// Package expenses implements the Operating Expenses module (Phase 3 of the
// accounting module) — tents are self-owned, so this replaces a
// vendor-payout ledger with straightforward outgoing-cost tracking instead.
package expenses

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/kumbh/capsule-booking/internal/models"
)

var validCategories = map[string]bool{
	"tent_maintenance": true, "transportation": true, "staff_salary": true,
	"cleaning": true, "electricity": true, "marketing": true, "rent": true,
	"insurance": true, "equipment": true, "repair": true, "other": true,
}

type Handler struct {
	db *pgxpool.Pool
}

func NewHandler(db *pgxpool.Pool) *Handler {
	return &Handler{db: db}
}

type Expense struct {
	ID             string    `json:"id"`
	ExpenseDate    string    `json:"expense_date"`
	Category       string    `json:"category"`
	Amount         float64   `json:"amount"`
	Tax            float64   `json:"tax"`
	PaymentMode    string    `json:"payment_mode"`
	AttachmentURL  *string   `json:"attachment_url"`
	Notes          string    `json:"notes"`
	CreatedBy      string    `json:"created_by"`
	CreatedByName  string    `json:"created_by_name,omitempty"`
	ApprovedBy     *string   `json:"approved_by"`
	ApprovedByName *string   `json:"approved_by_name,omitempty"`
	CreatedAt      time.Time `json:"created_at"`
}

// Create — POST /admin/expenses (multipart form: expense_date, category,
// amount, tax, payment_mode, notes, attachment file field optional)
func (h *Handler) Create(c *gin.Context) {
	userID := c.GetString("user_id")

	expenseDate := strings.TrimSpace(c.PostForm("expense_date"))
	category := strings.TrimSpace(c.PostForm("category"))
	amountStr := strings.TrimSpace(c.PostForm("amount"))
	taxStr := strings.TrimSpace(c.PostForm("tax"))
	paymentMode := strings.TrimSpace(c.PostForm("payment_mode"))
	notes := strings.TrimSpace(c.PostForm("notes"))

	if expenseDate == "" || category == "" || amountStr == "" {
		c.JSON(http.StatusBadRequest, models.APIResponse{
			Error: "expense_date, category and amount are required",
		})
		return
	}
	if !validCategories[category] {
		c.JSON(http.StatusBadRequest, models.APIResponse{Error: "Invalid category"})
		return
	}
	if _, err := time.Parse("2006-01-02", expenseDate); err != nil {
		c.JSON(http.StatusBadRequest, models.APIResponse{Error: "expense_date must be YYYY-MM-DD"})
		return
	}
	var amount, tax float64
	if _, err := fmt.Sscanf(amountStr, "%f", &amount); err != nil || amount <= 0 {
		c.JSON(http.StatusBadRequest, models.APIResponse{Error: "amount must be a positive number"})
		return
	}
	if taxStr != "" {
		fmt.Sscanf(taxStr, "%f", &tax)
	}
	if paymentMode == "" {
		paymentMode = "bank_transfer"
	}

	var attachmentURL *string
	if file, header, err := c.Request.FormFile("attachment"); err == nil {
		defer file.Close()
		ext := strings.ToLower(filepath.Ext(header.Filename))
		allowed := map[string]bool{".jpg": true, ".jpeg": true, ".png": true, ".pdf": true}
		if !allowed[ext] {
			c.JSON(http.StatusBadRequest, models.APIResponse{Error: "Attachment must be JPG, PNG or PDF"})
			return
		}
		if header.Size > 5*1024*1024 {
			c.JSON(http.StatusBadRequest, models.APIResponse{Error: "Attachment must be under 5MB"})
			return
		}
		uploadDir := "uploads/expenses"
		if err := os.MkdirAll(uploadDir, 0755); err != nil {
			c.JSON(http.StatusInternalServerError, models.APIResponse{Error: "Failed to create upload directory"})
			return
		}
		filename := fmt.Sprintf("%d_%s%s", time.Now().UnixNano(), uuid.New().String()[:8], ext)
		if err := c.SaveUploadedFile(header, filepath.Join(uploadDir, filename)); err != nil {
			c.JSON(http.StatusInternalServerError, models.APIResponse{Error: "Failed to save attachment"})
			return
		}
		url := fmt.Sprintf("/uploads/expenses/%s", filename)
		attachmentURL = &url
	}

	id := uuid.New()
	_, err := h.db.Exec(context.Background(), `
        INSERT INTO expenses (id, expense_date, category, amount, tax, payment_mode,
            attachment_url, notes, created_by, created_at, updated_at)
        VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,NOW(),NOW())
    `, id, expenseDate, category, amount, tax, paymentMode, attachmentURL, notes, userID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, models.APIResponse{Error: "Failed to save expense: " + err.Error()})
		return
	}

	c.JSON(http.StatusCreated, models.APIResponse{Success: true, Message: "Expense recorded", Data: gin.H{"id": id}})
}

// List — GET /admin/expenses?category=&from=&to=&page=&limit=
func (h *Handler) List(c *gin.Context) {
	ctx := context.Background()
	where := "WHERE 1=1"
	args := []interface{}{}

	if cat := c.Query("category"); cat != "" {
		args = append(args, cat)
		where += fmt.Sprintf(" AND e.category = $%d", len(args))
	}
	if from := c.Query("from"); from != "" {
		args = append(args, from)
		where += fmt.Sprintf(" AND e.expense_date >= $%d", len(args))
	}
	if to := c.Query("to"); to != "" {
		args = append(args, to)
		where += fmt.Sprintf(" AND e.expense_date <= $%d", len(args))
	}

	var total int
	h.db.QueryRow(ctx, "SELECT COUNT(*) FROM expenses e "+where, args...).Scan(&total)

	page, limit := 1, 25
	fmt.Sscanf(c.DefaultQuery("page", "1"), "%d", &page)
	fmt.Sscanf(c.DefaultQuery("limit", "25"), "%d", &limit)
	if page < 1 {
		page = 1
	}
	if limit < 1 || limit > 200 {
		limit = 25
	}
	offset := (page - 1) * limit

	args = append(args, limit, offset)
	rows, err := h.db.Query(ctx, fmt.Sprintf(`
        SELECT e.id, e.expense_date, e.category, e.amount, e.tax, e.payment_mode,
               e.attachment_url, COALESCE(e.notes,''), e.created_by, cu.name,
               e.approved_by, au.name, e.created_at
        FROM expenses e
        JOIN users cu ON cu.id = e.created_by
        LEFT JOIN users au ON au.id = e.approved_by
        %s ORDER BY e.expense_date DESC, e.created_at DESC LIMIT $%d OFFSET $%d
    `, where, len(args)-1, len(args)), args...)
	if err != nil {
		c.JSON(http.StatusInternalServerError, models.APIResponse{Error: "Failed to load expenses"})
		return
	}
	defer rows.Close()

	list := []Expense{}
	for rows.Next() {
		var e Expense
		var expDate time.Time
		var approvedByName *string
		if err := rows.Scan(&e.ID, &expDate, &e.Category, &e.Amount, &e.Tax, &e.PaymentMode,
			&e.AttachmentURL, &e.Notes, &e.CreatedBy, &e.CreatedByName,
			&e.ApprovedBy, &approvedByName, &e.CreatedAt); err != nil {
			continue
		}
		e.ExpenseDate = expDate.Format("2006-01-02")
		e.ApprovedByName = approvedByName
		list = append(list, e)
	}

	totalPages := (total + limit - 1) / limit
	if totalPages < 1 {
		totalPages = 1
	}
	c.JSON(http.StatusOK, models.APIResponse{Success: true, Data: gin.H{
		"expenses":   list,
		"pagination": gin.H{"total": total, "page": page, "limit": limit, "total_pages": totalPages},
	}})
}

// Approve — PATCH /admin/expenses/:id/approve
func (h *Handler) Approve(c *gin.Context) {
	adminID := c.GetString("user_id")
	id := c.Param("id")

	tag, err := h.db.Exec(context.Background(), `
        UPDATE expenses SET approved_by = $1, updated_at = NOW() WHERE id = $2
    `, adminID, id)
	if err != nil || tag.RowsAffected() == 0 {
		c.JSON(http.StatusNotFound, models.APIResponse{Error: "Expense not found"})
		return
	}
	c.JSON(http.StatusOK, models.APIResponse{Success: true, Message: "Expense approved"})
}

// Delete — DELETE /admin/expenses/:id
func (h *Handler) Delete(c *gin.Context) {
	id := c.Param("id")
	tag, err := h.db.Exec(context.Background(), `DELETE FROM expenses WHERE id = $1`, id)
	if err != nil || tag.RowsAffected() == 0 {
		c.JSON(http.StatusNotFound, models.APIResponse{Error: "Expense not found"})
		return
	}
	c.JSON(http.StatusOK, models.APIResponse{Success: true, Message: "Expense deleted"})
}
