package main

import (
	"context"
	"log"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/gin-contrib/cors"
	"github.com/gin-gonic/gin"
	"github.com/kumbh/capsule-booking/internal/admin"
	"github.com/kumbh/capsule-booking/internal/audit"
	"github.com/kumbh/capsule-booking/internal/auth"
	"github.com/kumbh/capsule-booking/internal/booking"
	"github.com/kumbh/capsule-booking/internal/checkinreminder"
	"github.com/kumbh/capsule-booking/internal/config"
	"github.com/kumbh/capsule-booking/internal/coupons"
	"github.com/kumbh/capsule-booking/internal/database"
	"github.com/kumbh/capsule-booking/internal/events"
	"github.com/kumbh/capsule-booking/internal/expenses"
	"github.com/kumbh/capsule-booking/internal/latearrival"
	"github.com/kumbh/capsule-booking/internal/mailer"
	"github.com/kumbh/capsule-booking/internal/middleware"
	"github.com/kumbh/capsule-booking/internal/news"
	"github.com/kumbh/capsule-booking/internal/notify"
	"github.com/kumbh/capsule-booking/internal/offers"
	"github.com/kumbh/capsule-booking/internal/payment"
	"github.com/kumbh/capsule-booking/internal/refund"
	"github.com/kumbh/capsule-booking/internal/review"
	"github.com/kumbh/capsule-booking/internal/settings"
	"github.com/kumbh/capsule-booking/internal/stay"
	"github.com/kumbh/capsule-booking/internal/stayclose"
	"github.com/kumbh/capsule-booking/internal/support"
	"github.com/kumbh/capsule-booking/internal/upload"
	"github.com/kumbh/capsule-booking/internal/whatsapp"
)

// blockPassportsFS wraps a static http.FileSystem and refuses to open
// anything under a "passports" path segment, so r.StaticFS("/uploads", ...)
// can keep serving everything else in ./uploads (tent photos, etc.) while
// passport/ID files stay reachable only through the signed
// GET /api/v1/passport/file/:filename route.
type blockPassportsFS struct{ http.FileSystem }

func (fs blockPassportsFS) Open(name string) (http.File, error) {
	if slices.Contains(strings.Split(name, "/"), "passports") {
		return nil, os.ErrNotExist
	}
	return fs.FileSystem.Open(name)
}

// isLocalhostOrigin reports whether an Origin header points at the local
// machine on any port — used to keep local development frictionless without
// loosening CORS in production.
func isLocalhostOrigin(origin string) bool {
	u, err := url.Parse(origin)
	if err != nil {
		return false
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return false
	}
	switch u.Hostname() {
	case "localhost", "127.0.0.1", "::1", "0.0.0.0":
		return true
	}
	return false
}

func main() {
	config.Load()
	database.Connect()
	defer database.Close()

	// ── Init shared services ──────────────────────────────────────────────
	m := mailer.New()
	auth.Mail = m // give auth handler access to mailer for password reset

	refundService := refund.NewService(database.Pool, m)
	admin.Refunds = refundService // admin cancellations refund too

	// nil when WHATSAPP_PHONE_NUMBER_ID/WHATSAPP_ACCESS_TOKEN aren't set —
	// every send call already treats a nil client as "WhatsApp disabled".
	waClient := whatsapp.NewClient(config.App.WhatsAppPhoneNumberID, config.App.WhatsAppAccessToken)
	if waClient == nil {
		log.Println("WhatsApp not configured (WHATSAPP_PHONE_NUMBER_ID/WHATSAPP_ACCESS_TOKEN missing) — booking confirmations will only go by email")
	}

	bookingHandler := booking.NewHandler(database.Pool, m, refundService)
	bookingHandler.StartExpirySweeper(context.Background())
	paymentHandler := payment.NewHandler(database.Pool, m, waClient)
	uploadHandler := upload.NewHandler(database.Pool)
	expensesHandler := expenses.NewHandler(database.Pool)
	notifyHandler := notify.NewHandler(database.Pool)
	newsHandler := news.NewHandler(database.Pool)
	eventsHandler := events.NewHandler(database.Pool)
	eventsHandler.StartReminderSweeper(context.Background())
	reminderSvc := checkinreminder.New(database.Pool, waClient)
	reminderSvc.Mail = func(to, subject, heading, body string) error {
		return m.Send(to, subject, "checkin_reminder.html", mailer.CheckinReminderEmailData{
			Heading:     heading,
			Body:        body,
			CheckInTime: stay.CheckInLabel,
		})
	}
	reminderSvc.Start(context.Background())
	stayclose.Start(context.Background(), database.Pool)
	lateSvc := latearrival.New(database.Pool)
	lateSvc.Mail = reminderSvc.Mail
	latearrival.StartRetention(context.Background(), database.Pool)
	mailer.SetContactProvider(func() (string, string) {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		var email, whatsapp, phone string
		_ = database.Pool.QueryRow(ctx, `
SELECT COALESCE((SELECT value FROM app_settings WHERE key = 'support_email'), ''),
       COALESCE((SELECT value FROM app_settings WHERE key = 'whatsapp_number'), ''),
       COALESCE((SELECT value FROM app_settings WHERE key = 'support_phone'), '')`).
			Scan(&email, &whatsapp, &phone)
		if strings.TrimSpace(whatsapp) != "" {
			phone = whatsapp
		}
		return strings.TrimSpace(email), strings.TrimSpace(phone)
	})
	offersHandler := offers.NewHandler(database.Pool)
	couponsHandler := coupons.NewHandler(database.Pool)
	auditHandler := audit.NewHandler(database.Pool)
	settingsHandler := settings.NewHandler(database.Pool)
	refundHandler := refund.NewHandler(refundService)
	reviewHandler := review.NewHandler(database.Pool)

	r := gin.New()
	r.Use(middleware.Logger())
	r.Use(middleware.Recovery())

	// Production origins are always allowed. In development we additionally
	// accept any localhost port, because the Flutter web dev server picks a
	// random one on every run.
	allowedOrigins := []string{
		"https://dac5sq4jtt2j7.cloudfront.net",
		"https://dfydr5zfpohrv.cloudfront.net",
		// Add other production origins here, e.g. a custom domain later.
	}
	isDev := os.Getenv("APP_ENV") != "production"

	r.Use(cors.New(cors.Config{
		AllowOriginFunc: func(origin string) bool {
			for _, o := range allowedOrigins {
				if origin == o {
					return true
				}
			}
			if isDev && isLocalhostOrigin(origin) {
				return true
			}
			return false
		},
		AllowMethods:     []string{"GET", "POST", "PUT", "PATCH", "DELETE", "OPTIONS"},
		AllowHeaders:     []string{"Origin", "Content-Type", "Authorization"},
		ExposeHeaders:    []string{"Content-Length", "Content-Disposition"},
		AllowCredentials: true,
		MaxAge:           12 * time.Hour,
	}))

	// ── Serve uploaded files statically — EXCEPT passports ─────────────────
	// Passport/ID photos are PII (name, DOB, document number, a face photo)
	// and used to be reachable by anyone who found or guessed a URL under
	// this mount. blockPassportsFS refuses to open anything whose path
	// contains "passports" regardless of where on disk it actually lives, so
	// the only way to reach one is the signed, short-lived
	// GET /api/v1/passport/file/:filename route registered below.
	r.StaticFS("/uploads", blockPassportsFS{http.Dir("./uploads")})
	r.GET("/passport-files/:name", upload.ServeLocalPassport)

	// ── Admin panel (static SPA, hash-routed) ─────────────────────────────
	// Served from the API origin so it needs no CORS entry of its own.
	// Visiting /admin redirects to /admin/ via gin's RedirectTrailingSlash.
	r.Static("/admin", "./web/admin")

	r.GET("/health", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"status": "ok", "time": time.Now()})
	})

	api := r.Group("/api/v1")

	// ── Public auth routes ────────────────────────────────────────────────
	authRoutes := api.Group("/auth")
	{
		authRoutes.POST("/register", auth.Register)
		authRoutes.POST("/login", auth.Login)
		authRoutes.POST("/refresh", auth.RefreshToken)
		authRoutes.POST("/forgot-password", auth.ForgotPassword) // Step 2 ✅
		authRoutes.POST("/reset-password", auth.ResetPassword)   // Step 2 ✅
	}

	// ── Razorpay webhook (public — authenticated by HMAC signature) ───────
	api.POST("/payments/webhook", refundHandler.Webhook)

	// ── Public tent routes ────────────────────────────────────────────────
	tents := api.Group("/tents")
	{
		tents.GET("", bookingHandler.ListTents)
		tents.GET("/availability", bookingHandler.CheckAvailability)
		tents.GET("/:id", bookingHandler.GetTent)
		tents.GET("/:id/reviews", reviewHandler.ListForTent)
		tents.GET("/:id/day-availability", bookingHandler.GetCalendarAvailability)
	}

	// ── Public exchange rates (for the app's currency preview) ────────────
	api.GET("/exchange-rates", bookingHandler.GetExchangeRates)

	// ── Public news routes ─────────────────────────────────────────────────
	api.GET("/news", newsHandler.List)

	// ── Public Kumbh Mela event-dates calendar ─────────────────────────────
	api.GET("/events", eventsHandler.List)

	// ── Public offers routes ────────────────────────────────────────────────
	api.GET("/offers", offersHandler.List)
	api.GET("/settings", settingsHandler.Get)
	api.GET("/coupons", couponsHandler.ListActive)
	api.GET("/coupons/validate", couponsHandler.Validate)

	// ── Protected guest routes ────────────────────────────────────────────
	guest := api.Group("")
	guest.Use(middleware.AuthRequired())
	guest.PATCH("/auth/profile", auth.UpdateProfile)
	{
		// Profile
		guest.GET("/auth/me", auth.Me)

		// Email verification
		guest.POST("/auth/verify-email", auth.VerifyEmail)
		guest.POST("/auth/resend-verification", auth.ResendVerification)
		guest.PATCH("/auth/update-email", auth.UpdateEmail)

		// Passport upload — Step 3 ✅. Files live in a private S3 bucket;
		// passport_url in every API response is a short-lived presigned S3
		// URL minted fresh on each read (see internal/upload/signing.go),
		// not a route this backend serves itself.
		guest.POST("/passport/upload", uploadHandler.UploadPassport)
		guest.GET("/passport/status", uploadHandler.GetPassportStatus)

		// Bookings
		guest.POST("/bookings", bookingHandler.CreateBooking)
		guest.GET("/bookings/my", bookingHandler.MyBookings)
		guest.GET("/bookings/:id", bookingHandler.GetBooking)
		guest.GET("/bookings/:id/qr", bookingHandler.GetQRCode) // Step 4 ✅
		guest.POST("/bookings/:id/self-checkin", bookingHandler.SelfCheckIn)
		guest.PATCH("/bookings/:id/cancel", bookingHandler.BlockCancelAfterCheckin, bookingHandler.CancelBooking)
		guest.POST("/bookings/:id/late-notice", lateSvc.Create)
		guest.POST("/bookings/:id/review", reviewHandler.Create)
		guest.GET("/bookings/:id/review", reviewHandler.GetForBooking)
		guest.GET("/tents/:id/my-review-booking", reviewHandler.MyReviewableBooking)

		// AI support chat (Groq) — authenticated so an anonymous caller
		// can't run up the API bill.
		guest.POST("/support/chat", support.Chat)

		// Snan/event reminders
		guest.POST("/events/:id/reminder", eventsHandler.SetReminder)
		guest.DELETE("/events/:id/reminder", eventsHandler.RemoveReminder)
		guest.GET("/events/:id/reminder", eventsHandler.GetReminder)

		// Payments
		guest.POST("/payments/create-order/:booking_id", paymentHandler.CreateOrder)
		guest.POST("/payments/verify", paymentHandler.VerifyPayment)

		// Refunds — Step 6 ✅
		guest.GET("/bookings/:id/refund-preview", refundHandler.Preview)
		guest.GET("/bookings/:id/refund", refundHandler.GetBookingRefund)
		guest.GET("/refunds/my", refundHandler.MyRefunds)
		guest.GET("/refunds/:id", refundHandler.GetRefund)

		// Wishlist
		guest.GET("/wishlist", bookingHandler.ListWishlist)
		guest.POST("/wishlist/:tent_id", bookingHandler.AddWishlist)
		guest.DELETE("/wishlist/:tent_id", bookingHandler.RemoveWishlist)

		// Notifications — Step 5 ✅
		guest.POST("/notifications/token", notifyHandler.SaveToken)
		guest.GET("/notifications", notifyHandler.GetNotifications)
		guest.PATCH("/notifications/read-all", notifyHandler.MarkAllRead)
		guest.PATCH("/notifications/:id/read", notifyHandler.MarkRead)
	}

	// ── Admin routes ──────────────────────────────────────────────────────
	adminRoutes := api.Group("/admin")
	adminRoutes.Use(middleware.AuthRequired())
	adminRoutes.Use(middleware.AdminOnly())
	adminRoutes.Use(middleware.AuditLog(database.Pool))
	{
		adminRoutes.GET("/audit-log", auditHandler.List)

		adminRoutes.POST("/notifications/broadcast", notifyHandler.Broadcast)

		adminRoutes.GET("/settings", settingsHandler.Get)
		adminRoutes.PUT("/settings", settingsHandler.Update)

		adminRoutes.GET("/dashboard", admin.GetDashboard)
		adminRoutes.GET("/finance/dashboard", admin.GetFinanceDashboard)
		adminRoutes.GET("/finance/revenue", admin.GetRevenueSummary)
		adminRoutes.GET("/finance/revenue/reports", admin.GetRevenueReports)
		adminRoutes.GET("/finance/payments", admin.GetPaymentTracking)
		adminRoutes.GET("/finance/exchange-rates", admin.GetExchangeRates)
		adminRoutes.POST("/finance/exchange-rates", admin.SetExchangeRate)
		adminRoutes.GET("/finance/fx-report", admin.GetFXReport)

		adminRoutes.GET("/tents", admin.ListTents)
		adminRoutes.POST("/tents", admin.CreateTent)
		adminRoutes.PUT("/tents/:id", admin.UpdateTent)
		adminRoutes.PATCH("/tents/:id/toggle", admin.ToggleTentStatus)
		adminRoutes.GET("/tents/:id/checkin-qr", admin.GetTentCheckinQR)
		adminRoutes.DELETE("/tents/:id", admin.DeleteTent)

		adminRoutes.GET("/news", newsHandler.ListAll)
		adminRoutes.POST("/news", newsHandler.Create)
		adminRoutes.PUT("/news/:id", newsHandler.Update)
		adminRoutes.DELETE("/news/:id", newsHandler.Delete)

		adminRoutes.GET("/events", eventsHandler.ListAll)
		adminRoutes.POST("/events", eventsHandler.Create)
		adminRoutes.PUT("/events/:id", eventsHandler.Update)
		adminRoutes.DELETE("/events/:id", eventsHandler.Delete)

		adminRoutes.GET("/offers", offersHandler.ListAll)
		adminRoutes.POST("/offers", offersHandler.Create)
		adminRoutes.PUT("/offers/:id", offersHandler.Update)
		adminRoutes.DELETE("/offers/:id", offersHandler.Delete)

		adminRoutes.GET("/coupons", couponsHandler.List)
		adminRoutes.POST("/coupons", couponsHandler.Create)
		adminRoutes.PATCH("/coupons/:id/toggle", couponsHandler.Toggle)
		adminRoutes.DELETE("/coupons/:id", couponsHandler.Delete)

		adminRoutes.GET("/bookings", admin.ListAllBookings)
		adminRoutes.GET("/bookings/export", admin.ExportBookingsCSV)
		adminRoutes.GET("/bookings/:id", admin.GetBookingDetail)
		adminRoutes.PATCH("/bookings/:id/status", admin.UpdateBookingStatus)
		adminRoutes.PATCH("/bookings/:id/notes", admin.UpdateBookingNotes)
		adminRoutes.POST("/bookings/:id/checkin", admin.CheckIn)
		adminRoutes.POST("/bookings/:id/hold", admin.SetNoShowHold)
		adminRoutes.POST("/bookings/:id/checkout", admin.CheckOut)

		// QR desk check-in: scan → look up → confirm → check in
		adminRoutes.GET("/checkin", admin.LookupByToken)
		adminRoutes.GET("/late-arrivals", lateSvc.AdminList)
		adminRoutes.GET("/tent-checkin-qrs", admin.ListTentCheckinQRs)
		adminRoutes.POST("/late-arrivals/:id/ack", lateSvc.AdminAck)
		adminRoutes.POST("/checkin-reminders/run", reminderSvc.RunNowHandler)

		adminRoutes.GET("/users", admin.ListAllUsers)
		adminRoutes.PATCH("/users/:id/passport", admin.ReviewPassport)

		adminRoutes.GET("/refunds", refundHandler.ListAll)
		adminRoutes.POST("/refunds/:id/approve", refundHandler.Approve)
		adminRoutes.POST("/refunds/:id/reject", refundHandler.Reject)
		adminRoutes.POST("/refunds/:id/retry", refundHandler.Retry)
		adminRoutes.GET("/refunds/:id/events", refundHandler.GetEvents)

		adminRoutes.POST("/expenses", expensesHandler.Create)
		adminRoutes.GET("/expenses", expensesHandler.List)
		adminRoutes.PATCH("/expenses/:id/approve", expensesHandler.Approve)
		adminRoutes.DELETE("/expenses/:id", expensesHandler.Delete)
	}

	// ── Graceful shutdown ─────────────────────────────────────────────────
	port := os.Getenv("APP_PORT")
	if port == "" {
		port = "5000"
	}

	srv := &http.Server{
		Addr:    ":" + port,
		Handler: r,
	}

	go func() {
		log.Printf("🚀 Server running on :%s", port)
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("Server error: %v", err)
		}
	}()

	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
	<-quit

	log.Println("Shutting down server...")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	srv.Shutdown(ctx)
	log.Println("Server stopped")
}
