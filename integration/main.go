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

	r.Static("/brand", "../static/brand")
	r.GET("/", func(c *gin.Context) {
		c.Data(http.StatusOK, "text/html; charset=utf-8", []byte(`<!doctype html>
<html lang="id"><head><meta charset="UTF-8"/><meta name="viewport" content="width=device-width,initial-scale=1.0"/>
<title>Compastian Integration API — Console (Go Gin)</title>
<link rel="icon" href="/brand/favicon.ico" sizes="any"/><link rel="icon" type="image/png" href="/brand/favicon-512.png"/><link rel="apple-touch-icon" href="/brand/apple-touch-icon.png"/>
<meta property="og:image" content="/brand/og-image.jpg"/><meta name="theme-color" content="#07090D"/>
<style>body{margin:0;min-height:100vh;font-family:'Segoe UI',system-ui,sans-serif;background:#07090d;background-image:radial-gradient(900px 550px at 88% -8%,rgba(255,106,26,.15),transparent 62%);color:#f3f4f6}.shell{max-width:1100px;margin:0 auto;padding:18px 16px}.glass{background:linear-gradient(155deg,rgba(255,255,255,.065),rgba(255,255,255,.018));border:1px solid rgba(255,255,255,.12);border-radius:20px;padding:20px}header{display:flex;align-items:center;justify-content:space-between;gap:12px;padding:12px 20px!important;border-radius:999px!important;margin-bottom:22px;flex-wrap:wrap}.brand{display:flex;align-items:center;gap:10px;text-decoration:none;color:#fff;font-weight:800;font-size:14.5px;letter-spacing:.05em}.brand img{height:32px}nav{display:flex;gap:12px;flex-wrap:wrap}nav a{color:#cbd5e1;text-decoration:none;font-size:13px}nav a:hover{color:#ff6a1a}pre{background:#0b0e15;border:1px solid rgba(255,255,255,.08);border-radius:12px;padding:12px;overflow:auto;max-height:360px;font-size:11.5px;color:#cbd5e1}</style></head><body><div class="shell">
<header class="glass"><a class="brand" href="/"><img src="/brand/logo-cg-dark-bg.png" alt="Compastian"/>COMPASTIAN <span style="font-weight:400;color:#9ca3af">INTEGRATION</span></a>
<nav><a href="http://localhost:8503/" target="_blank">Search DSL ↗</a><a href="http://localhost:8502/" target="_blank">Webhook ↗</a><a href="http://localhost:5173/" target="_blank">Command ↗</a><a href="http://localhost:3000/" target="_blank">Marketfront ↗</a></nav></header>
<div style="font-family:monospace;font-size:11px;color:#ff6a1a;letter-spacing:.14em">GO GIN • HMAC-SHA256 • WORDPRESS ADAPTER</div>
<h1 style="margin:6px 0 12px">Integration Event Queue Console</h1>
<div class="glass"><pre id="out">Memuat event...</pre></div></div><script>
fetch('/api/v1/integrations/events').then(r=>r.json()).then(d=>{document.getElementById('out').textContent=JSON.stringify(d,null,2);});
</script></body></html>`))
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
