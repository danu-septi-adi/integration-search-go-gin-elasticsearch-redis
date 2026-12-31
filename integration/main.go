package main

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
)

type WordPressSubmission struct {
	Name    string `json:"name" binding:"required"`
	Email   string `json:"email" binding:"required"`
	Topic   string `json:"topic"`
	Message string `json:"message" binding:"required"`
	Source  string `json:"source"`
}

type IntegrationEvent struct {
	ID            string              `json:"id"`
	FormType      string              `json:"formType"`
	TargetService string              `json:"targetService"`
	CorrelationID string              `json:"correlationId"`
	VerifiedHMAC  bool                `json:"verifiedHmac"`
	ReceivedAt    time.Time           `json:"receivedAt"`
	Payload       WordPressSubmission `json:"payload"`
}

type IntegrationHub struct {
	mu     sync.RWMutex
	events []IntegrationEvent
}

func targetForForm(formType string) string {
	switch strings.ToLower(formType) {
	case "career", "recruitment":
		return "laravel-hr-service (:8103)"
	case "contact", "partnership":
		return "laravel-crm-service (:8104)"
	default:
		return "laravel-administration (:8105)"
	}
}

func checkHMAC(body []byte, secret, sigHeader string) bool {
	if sigHeader == "" {
		return false
	}
	sigHex := strings.TrimPrefix(strings.TrimSpace(sigHeader), "sha256=")
	provided, err := hex.DecodeString(sigHex)
	if err != nil {
		return false
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	return hmac.Equal(provided, mac.Sum(nil))
}

func main() {
	secret := os.Getenv("INTEGRATION_HMAC_SECRET")
	if secret == "" {
		secret = "compastian-dev-hmac-secret"
	}
	enforce := os.Getenv("INTEGRATION_ENFORCE_HMAC") == "true"
	port := os.Getenv("PORT")
	if port == "" {
		port = "8501"
	}

	hub := &IntegrationHub{}
	r := gin.Default()
	r.Use(func(c *gin.Context) {
		c.Header("Access-Control-Allow-Origin", "*")
		c.Header("Access-Control-Allow-Methods", "GET,POST,OPTIONS")
		c.Header("Access-Control-Allow-Headers", "Content-Type,X-Correlation-ID,X-Compastian-Signature")
		if c.Request.Method == http.MethodOptions {
			c.AbortWithStatus(http.StatusNoContent)
			return
		}
		c.Next()
	})

	r.GET("/health/live", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"status": "ok", "service": "integration-service"})
	})
	r.GET("/health/ready", func(c *gin.Context) {
		hub.mu.RLock()
		n := len(hub.events)
		hub.mu.RUnlock()
		c.JSON(http.StatusOK, gin.H{"status": "ready", "service": "integration-service", "events": n})
	})

	// WordPress -> Go Gin -> Laravel HR / CRM adapter
	r.POST("/api/v1/integrations/wordpress/:formType", func(c *gin.Context) {
		formType := c.Param("formType")
		corrID := c.GetHeader("X-Correlation-ID")
		if corrID == "" {
			corrID = strconv.FormatInt(time.Now().UnixNano(), 36)
		}
		raw, err := io.ReadAll(io.LimitReader(c.Request.Body, 1<<20))
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "failed reading request body"})
			return
		}
		verified := checkHMAC(raw, secret, c.GetHeader("X-Compastian-Signature"))
		if enforce && !verified {
			c.JSON(http.StatusUnauthorized, gin.H{"error": "invalid HMAC-SHA256 signature", "correlationId": corrID})
			return
		}

		var sub WordPressSubmission
		if err := json.Unmarshal(raw, &sub); err != nil || sub.Name == "" || sub.Email == "" || sub.Message == "" {
			c.JSON(http.StatusBadRequest, gin.H{"error": "name, email, and message are required"})
			return
		}
		if sub.Source == "" {
			sub.Source = "wordpress-company-profile"
		}

		evt := IntegrationEvent{
			ID:            corrID,
			FormType:      formType,
			TargetService: targetForForm(formType),
			CorrelationID: corrID,
			VerifiedHMAC:  verified,
			ReceivedAt:    time.Now().UTC(),
			Payload:       sub,
		}
		hub.mu.Lock()
		hub.events = append(hub.events, evt)
		if len(hub.events) > 200 {
			hub.events = hub.events[len(hub.events)-200:]
		}
		hub.mu.Unlock()

		c.JSON(http.StatusAccepted, gin.H{
			"status":        "queued",
			"targetService": evt.TargetService,
			"correlationId": evt.CorrelationID,
			"verifiedHmac":  evt.VerifiedHMAC,
		})
	})

	r.GET("/api/v1/integrations/events", func(c *gin.Context) {
		hub.mu.RLock()
		defer hub.mu.RUnlock()
		c.JSON(http.StatusOK, gin.H{"count": len(hub.events), "data": hub.events})
	})

	log.Printf("[integration-service] listening on :%s (enforceHMAC=%v)", port, enforce)
	_ = r.Run(":" + port)
}
