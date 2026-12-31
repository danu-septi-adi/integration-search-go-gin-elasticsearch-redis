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
	r.Static("/brand", "../static/brand")
	r.GET("/", func(c *gin.Context) {
		c.Data(http.StatusOK, "text/html; charset=utf-8", []byte(`<!doctype html>
<html lang="id"><head><meta charset="UTF-8"/><meta name="viewport" content="width=device-width,initial-scale=1.0"/>
<title>Compastian Webhook Service — Console (Go Gin)</title>
<link rel="icon" href="/brand/favicon.ico" sizes="any"/><link rel="icon" type="image/png" href="/brand/favicon-512.png"/><link rel="apple-touch-icon" href="/brand/apple-touch-icon.png"/>
<meta property="og:image" content="/brand/og-image.jpg"/><meta name="theme-color" content="#07090D"/>
<style>body{margin:0;min-height:100vh;font-family:'Segoe UI',system-ui,sans-serif;background:#07090d;background-image:radial-gradient(900px 550px at 88% -8%,rgba(255,106,26,.15),transparent 62%);color:#f3f4f6}.shell{max-width:1100px;margin:0 auto;padding:18px 16px}.glass{background:linear-gradient(155deg,rgba(255,255,255,.065),rgba(255,255,255,.018));border:1px solid rgba(255,255,255,.12);border-radius:20px;padding:20px}header{display:flex;align-items:center;justify-content:space-between;gap:12px;padding:12px 20px!important;border-radius:999px!important;margin-bottom:22px;flex-wrap:wrap}.brand{display:flex;align-items:center;gap:10px;text-decoration:none;color:#fff;font-weight:800;font-size:14.5px;letter-spacing:.05em}.brand img{height:32px}nav{display:flex;gap:12px;flex-wrap:wrap}nav a{color:#cbd5e1;text-decoration:none;font-size:13px}nav a:hover{color:#ff6a1a}pre{background:#0b0e15;border:1px solid rgba(255,255,255,.08);border-radius:12px;padding:12px;overflow:auto;max-height:260px;font-size:11.5px;color:#cbd5e1}</style></head><body><div class="shell">
<header class="glass"><a class="brand" href="/"><img src="/brand/logo-cg-dark-bg.png" alt="Compastian"/>COMPASTIAN <span style="font-weight:400;color:#9ca3af">WEBHOOK</span></a>
<nav><a href="http://localhost:8503/" target="_blank">Search DSL ↗</a><a href="http://localhost:8501/" target="_blank">Integration ↗</a><a href="http://localhost:5173/" target="_blank">Command ↗</a><a href="http://localhost:3000/" target="_blank">Marketfront ↗</a></nav></header>
<div style="font-family:monospace;font-size:11px;color:#ff6a1a;letter-spacing:.14em">GO GIN • REPLAY GUARD • IDEMPOTENCY • DLQ</div>
<h1 style="margin:6px 0 12px">Webhook Deliveries &amp; DLQ Console</h1>
<div class="glass" style="margin-bottom:14px"><h3 style="margin:0 0 8px">Deliveries</h3><pre id="del">Memuat...</pre></div>
<div class="glass"><h3 style="margin:0 0 8px">Dead Letter Queue (DLQ)</h3><pre id="dlq">Memuat...</pre></div></div><script>
fetch('/api/v1/webhooks/deliveries').then(r=>r.json()).then(d=>{document.getElementById('del').textContent=JSON.stringify(d,null,2);});
fetch('/api/v1/webhooks/dlq').then(r=>r.json()).then(d=>{document.getElementById('dlq').textContent=JSON.stringify(d,null,2);});
</script></body></html>`))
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
