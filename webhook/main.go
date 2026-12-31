package main

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"log"
	"math"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
)

type DeliveryRecord struct {
	ID             string         `json:"id"`
	Provider       string         `json:"provider"`
	IdempotencyKey string         `json:"idempotencyKey"`
	CorrelationID  string         `json:"correlationId"`
	Status         string         `json:"status"` // accepted | duplicate | rejected | dlq
	Reason         string         `json:"reason,omitempty"`
	ReceivedAt     time.Time      `json:"receivedAt"`
	Payload        map[string]any `json:"payload,omitempty"`
}

type WebhookStore struct {
	mu         sync.RWMutex
	secret     string
	seenKeys   map[string]time.Time
	deliveries []DeliveryRecord
	dlq        []DeliveryRecord
}

func verifyHMAC(body []byte, secret, header string) bool {
	if header == "" {
		return false
	}
	sigHex := strings.TrimPrefix(strings.TrimSpace(header), "sha256=")
	provided, err := hex.DecodeString(sigHex)
	if err != nil {
		return false
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	return hmac.Equal(provided, mac.Sum(nil))
}

func (s *WebhookStore) record(rec DeliveryRecord) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.deliveries = append(s.deliveries, rec)
	if len(s.deliveries) > 200 {
		s.deliveries = s.deliveries[len(s.deliveries)-200:]
	}
	if rec.Status == "dlq" {
		s.dlq = append(s.dlq, rec)
	}
}

func (s *WebhookStore) checkAndMarkIdempotency(key string, ttl time.Duration) bool {
	if key == "" {
		return false
	}
	now := time.Now().UTC()
	s.mu.Lock()
	defer s.mu.Unlock()
	// Prune expired keys
	for k, exp := range s.seenKeys {
		if now.After(exp) {
			delete(s.seenKeys, k)
		}
	}
	if exp, exists := s.seenKeys[key]; exists && now.Before(exp) {
		return true // duplicate!
	}
	s.seenKeys[key] = now.Add(ttl)
	return false
}

func main() {
	secret := os.Getenv("WEBHOOK_SECRET")
	if secret == "" {
		secret = "compastian-dev-hmac-secret"
	}
	enforce := os.Getenv("WEBHOOK_ENFORCE_HMAC") != "false"
	port := os.Getenv("PORT")
	if port == "" {
		port = "8502"
	}

	store := &WebhookStore{
		secret:   secret,
		seenKeys: map[string]time.Time{},
	}

	r := gin.Default()
	r.Use(func(c *gin.Context) {
		c.Header("Access-Control-Allow-Origin", "*")
		c.Header("Access-Control-Allow-Methods", "GET,POST,OPTIONS")
		c.Header("Access-Control-Allow-Headers", "Content-Type,X-Correlation-ID,X-Idempotency-Key,X-Compastian-Signature,X-Compastian-Timestamp")
		if c.Request.Method == http.MethodOptions {
			c.AbortWithStatus(http.StatusNoContent)
			return
		}
		c.Next()
	})
	r.GET("/health/live", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"status": "ok", "service": "webhook-service"})
	})
	r.GET("/health/ready", func(c *gin.Context) {
		store.mu.RLock()
		dCount, qCount := len(store.deliveries), len(store.dlq)
		store.mu.RUnlock()
		c.JSON(http.StatusOK, gin.H{
			"status":     "ready",
			"service":    "webhook-service",
			"deliveries": dCount,
			"dlqCount":   qCount,
		})
	})

	r.POST("/api/v1/webhooks/:provider", func(c *gin.Context) {
		provider := c.Param("provider")
		corrID := c.GetHeader("X-Correlation-ID")
		if corrID == "" {
			corrID = strconv.FormatInt(time.Now().UnixNano(), 36)
		}
		idemKey := c.GetHeader("X-Idempotency-Key")
		sig := c.GetHeader("X-Compastian-Signature")
		tsRaw := c.GetHeader("X-Compastian-Timestamp")

		rawBody, err := io.ReadAll(io.LimitReader(c.Request.Body, 1<<20))
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "failed reading payload"})
			return
		}

		// Timestamp replay-window guard (5 minutes)
		if tsRaw != "" {
			if tsUnix, err := strconv.ParseInt(tsRaw, 10, 64); err == nil {
				if math.Abs(float64(time.Now().Unix()-tsUnix)) > 300 {
					rec := DeliveryRecord{
						ID: corrID, Provider: provider, IdempotencyKey: idemKey, CorrelationID: corrID,
						Status: "rejected", Reason: "timestamp outside 5m replay window", ReceivedAt: time.Now().UTC(),
					}
					store.record(rec)
					c.JSON(http.StatusUnauthorized, rec)
					return
				}
			}
		}

		// Constant-time HMAC-SHA256 verification
		if enforce && !verifyHMAC(rawBody, store.secret, sig) {
			rec := DeliveryRecord{
				ID: corrID, Provider: provider, IdempotencyKey: idemKey, CorrelationID: corrID,
				Status: "rejected", Reason: "invalid HMAC-SHA256 signature", ReceivedAt: time.Now().UTC(),
			}
			store.record(rec)
			c.JSON(http.StatusUnauthorized, rec)
			return
		}

		// Redis-equivalent TTL idempotency deduplication
		if store.checkAndMarkIdempotency(idemKey, 24*time.Hour) {
			rec := DeliveryRecord{
				ID: corrID, Provider: provider, IdempotencyKey: idemKey, CorrelationID: corrID,
				Status: "duplicate", Reason: "idempotency key already processed", ReceivedAt: time.Now().UTC(),
			}
			store.record(rec)
			c.JSON(http.StatusOK, rec)
			return
		}

		var payload map[string]any
		if err := json.Unmarshal(rawBody, &payload); err != nil {
			rec := DeliveryRecord{
				ID: corrID, Provider: provider, IdempotencyKey: idemKey, CorrelationID: corrID,
				Status: "dlq", Reason: "malformed JSON routed to DLQ", ReceivedAt: time.Now().UTC(),
			}
			store.record(rec)
			c.JSON(http.StatusAccepted, rec)
			return
		}

		rec := DeliveryRecord{
			ID: corrID, Provider: provider, IdempotencyKey: idemKey, CorrelationID: corrID,
			Status: "accepted", ReceivedAt: time.Now().UTC(), Payload: payload,
		}
		store.record(rec)
		c.JSON(http.StatusAccepted, rec)
	})

	r.GET("/api/v1/webhooks/deliveries", func(c *gin.Context) {
		store.mu.RLock()
		defer store.mu.RUnlock()
		c.JSON(http.StatusOK, gin.H{"count": len(store.deliveries), "data": store.deliveries})
	})

	r.GET("/api/v1/webhooks/dlq", func(c *gin.Context) {
		store.mu.RLock()
		defer store.mu.RUnlock()
		c.JSON(http.StatusOK, gin.H{"count": len(store.dlq), "data": store.dlq})
	})

	log.Printf("[webhook-service] listening on :%s (enforceHMAC=%v)", port, enforce)
	_ = r.Run(":" + port)
}
