package config

import (
	"log"
	"os"
	"strconv"

	"github.com/joho/godotenv"
)

type Config struct {
	AppPort    string
	AppEnv     string
	DBHost     string
	DBPort     string
	DBUser     string
	DBPassword string
	DBName     string
	DBSSLMode  string

	JWTSecret             string
	JWTExpiryHours        int
	JWTRefreshExpiryHours int

	RazorpayKeyID         string
	RazorpayKeySecret     string
	RazorpayWebhookSecret string

	// Refunds
	RefundPolicyTiers       string // "hours:percent,..." e.g. "168:100,72:75,24:50"
	RefundSpeed             string // normal | optimum
	RefundETADaysMin        int
	RefundETADaysMax        int
	RefundAllowAfterCheckIn bool

	SMTPHost string
	SMTPPort int
	SMTPUser string
	SMTPPass string
	SMTPFrom string

	AdminEmail    string
	AdminPassword string

	RateLimitRPS int

	// News — NewsAPI.org is tried first, GNews.io on failure. Keys live
	// server-side only; the app never sees them, it just calls our /news.
	NewsAPIKey string
	GNewsKey   string

	// WhatsApp — Meta Cloud API. Both empty means WhatsApp sending is
	// disabled; every call site treats that as normal, not an error.
	WhatsAppPhoneNumberID string
	WhatsAppAccessToken   string
}

var App *Config

func Load() {
	if err := godotenv.Load(); err != nil {
		log.Println("No .env file found, reading from environment")
	}

	App = &Config{
		AppPort:               getEnv("APP_PORT", "8080"),
		AppEnv:                getEnv("APP_ENV", "development"),
		DBHost:                getEnv("DB_HOST", "localhost"),
		DBPort:                getEnv("DB_PORT", "5432"),
		DBUser:                getEnv("DB_USER", "postgres"),
		DBPassword:            getEnv("DB_PASSWORD", ""),
		DBName:                getEnv("DB_NAME", "kumbh_capsule"),
		DBSSLMode:             getEnv("DB_SSLMODE", "disable"),
		JWTSecret:             getEnv("JWT_SECRET", "change_me"),
		JWTExpiryHours:        getEnvInt("JWT_EXPIRY_HOURS", 72),
		JWTRefreshExpiryHours: getEnvInt("JWT_REFRESH_EXPIRY_HOURS", 168),
		RazorpayKeyID:         getEnv("RAZORPAY_KEY_ID", ""),
		RazorpayKeySecret:     getEnv("RAZORPAY_KEY_SECRET", ""),
		RazorpayWebhookSecret: getEnv("RAZORPAY_WEBHOOK_SECRET", ""),

		RefundPolicyTiers:       getEnv("REFUND_POLICY_TIERS", "0:100"),
		RefundSpeed:             getEnv("REFUND_SPEED", "normal"),
		RefundETADaysMin:        getEnvInt("REFUND_ETA_DAYS_MIN", 3),
		RefundETADaysMax:        getEnvInt("REFUND_ETA_DAYS_MAX", 4),
		RefundAllowAfterCheckIn: getEnv("REFUND_ALLOW_AFTER_CHECKIN", "false") == "true",

		SMTPHost:      getEnv("SMTP_HOST", "smtp.gmail.com"),
		SMTPPort:      getEnvInt("SMTP_PORT", 587),
		SMTPUser:      getEnv("SMTP_USER", ""),
		SMTPPass:      getEnv("SMTP_PASS", ""),
		SMTPFrom:      getEnv("SMTP_FROM", ""),
		AdminEmail:    getEnv("ADMIN_EMAIL", "admin@kumbhcapsule.com"),
		AdminPassword: getEnv("ADMIN_PASSWORD", "Admin@123"),
		RateLimitRPS:  getEnvInt("RATE_LIMIT_RPS", 10),

		NewsAPIKey: getEnv("NEWSAPI_KEY", ""),
		GNewsKey:   getEnv("GNEWS_KEY", ""),

		WhatsAppPhoneNumberID: getEnv("WHATSAPP_PHONE_NUMBER_ID", ""),
		WhatsAppAccessToken:   getEnv("WHATSAPP_ACCESS_TOKEN", ""),
	}
}

func getEnv(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func getEnvInt(key string, fallback int) int {
	if v := os.Getenv(key); v != "" {
		if i, err := strconv.Atoi(v); err == nil {
			return i
		}
	}
	return fallback
}
