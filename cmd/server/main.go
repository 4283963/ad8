package main

import (
	"log"
	"net/http"
	"os"
	"strconv"

	"quota-api/internal/alert"
	"quota-api/internal/handler"
	"quota-api/internal/mailer"
	"quota-api/internal/quota"
	"quota-api/internal/redisclient"
)

func main() {
	redisAddr := getEnv("REDIS_ADDR", "localhost:6379")
	redisPass := getEnv("REDIS_PASSWORD", "")
	redisDB := 0

	smtpHost := getEnv("SMTP_HOST", "smtp.example.com")
	smtpPort, _ := strconv.Atoi(getEnv("SMTP_PORT", "587"))
	smtpUser := getEnv("SMTP_USER", "")
	smtpPass := getEnv("SMTP_PASSWORD", "")
	smtpFrom := getEnv("SMTP_FROM", "quota@example.com")
	smtpInsecure, _ := strconv.ParseBool(getEnv("SMTP_INSECURE", "false"))

	alertThreshold, _ := strconv.ParseFloat(getEnv("ALERT_THRESHOLD", "95"), 64)
	alertCooldown, _ := strconv.Atoi(getEnv("ALERT_COOLDOWN", "86400"))

	maxBytes := int64(50 * 1024 * 1024 * 1024)

	store := redisclient.New(redisclient.Config{
		Addr:     redisAddr,
		Password: redisPass,
		DB:       redisDB,
	})
	defer store.Close()

	if err := store.Ping(nil); err != nil {
		log.Fatalf("failed to connect to redis: %v", err)
	}

	mailSender := mailer.New(mailer.Config{
		Host:     smtpHost,
		Port:     smtpPort,
		Username: smtpUser,
		Password: smtpPass,
		From:     smtpFrom,
		Insecure: smtpInsecure,
	})

	alertMgr := alert.NewManager(store, mailSender, alert.Config{
		ThresholdPercent: alertThreshold,
		MaxBytes:         maxBytes,
		AlertCooldown:    alertCooldown,
	})

	checker := quota.NewChecker(store, maxBytes)
	checker.SetAlertHook(alertMgr.CheckAndAlert)

	h := handler.New(checker, store)

	mux := http.NewServeMux()
	mux.HandleFunc("/api/upload/check", h.Upload)
	mux.HandleFunc("/api/upload/reserve", h.UploadAndReserve)
	mux.HandleFunc("/api/upload/rollback", h.Rollback)
	mux.HandleFunc("/api/email/set", h.SetEmail)
	mux.HandleFunc("/api/email/get", h.GetEmail)

	addr := getEnv("SERVER_ADDR", ":8080")
	log.Printf("quota server starting on %s (max bytes per group: %d, alert threshold: %.1f%%)", addr, maxBytes, alertThreshold)
	if err := http.ListenAndServe(addr, mux); err != nil {
		log.Fatalf("server failed: %v", err)
	}
}

func getEnv(key, fallback string) string {
	if v, ok := os.LookupEnv(key); ok {
		return v
	}
	return fallback
}
