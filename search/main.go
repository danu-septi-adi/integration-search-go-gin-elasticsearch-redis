package main

import (
	"bytes"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
)

type ProductDoc struct {
	Slug        string   `json:"slug"`
	SKU         string   `json:"sku"`
	Name        string   `json:"name"`
	Category    string   `json:"category"`
	Price       float64  `json:"price"`
	Currency    string   `json:"currency"`
	IsFree      bool     `json:"isFree"`
	Rating      float64  `json:"rating"`
	Summary     string   `json:"summary"`
	TechStack   []string `json:"techStack"`
	Featured    bool     `json:"featured"`
	Image       string   `json:"image"`
	ExternalURL string   `json:"externalUrl"`
}

type SearchHit struct {
	Score      float64             `json:"_score"`
	Source     ProductDoc          `json:"_source"`
	Highlights map[string][]string `json:"highlight,omitempty"`
}

type PriceStats struct {
	Count int     `json:"count"`
	Min   float64 `json:"min"`
	Max   float64 `json:"max"`
	Avg   float64 `json:"avg"`
}

type CategoryBucket struct {
	Key      string `json:"key"`
	DocCount int    `json:"doc_count"`
}

type SearchIndex struct {
	mu       sync.RWMutex
	docs     []ProductDoc
	esURL    string
	index    string
	catURL   string
	lastSync time.Time
	source   string
}

func defaultSeedDocs() []ProductDoc {
	return []ProductDoc{
		{Slug: "d-slim", SKU: "CG-AND-001", Name: "D-Slim Offline Compressor", Category: "Android", Price: 0, Currency: "IDR", IsFree: true, Rating: 4.9, Summary: "Kompres foto, video, PDF, Office, dan ZIP langsung di HP tanpa server.", TechStack: []string{"Android", "Kotlin", "Offline"}, Featured: true},
		{Slug: "tvku", SKU: "CG-AND-002", Name: "TVKu Streaming (1,41 MB)", Category: "Android", Price: 0, Currency: "IDR", IsFree: true, Rating: 4.9, Summary: "Streaming TV Indonesia ringan untuk Android TV & STB RAM 1 GB.", TechStack: []string{"Android TV", "HLS"}, Featured: true},
		{Slug: "ketuk2x", SKU: "CG-AND-003", Name: "Ketuk2x Screen Utility", Category: "Android", Price: 0, Currency: "IDR", IsFree: true, Rating: 4.8, Summary: "Nyalakan & matikan layar tanpa tombol power, hanya 36,4 KB.", TechStack: []string{"Android", "Accessibility"}, Featured: true},
		{Slug: "jasa-pembuatan-website", SKU: "CG-SRV-006", Name: "Jasa Pembuatan Website & Landing Page", Category: "Layanan & Jasa", Price: 1500000, Currency: "IDR", IsFree: false, Rating: 5.0, Summary: "Company profile, landing page, dan optimasi SEO/GEO.", TechStack: []string{"Next.js", "WordPress", "SEO/GEO"}, Featured: true},
		{Slug: "jasa-aplikasi-web-enterprise", SKU: "CG-SRV-007", Name: "Jasa Aplikasi Web, ERP & CRM Kustom", Category: "Layanan & Jasa", Price: 4500000, Currency: "IDR", IsFree: false, Rating: 5.0, Summary: "Sistem operasional bisnis end-to-end dengan REST API & Docker.", TechStack: []string{"Laravel", "NestJS", "PostgreSQL"}, Featured: true},
		{Slug: "jasa-bot-telegram-otomatisasi", SKU: "CG-SRV-009", Name: "Jasa Bot Telegram & Otomatisasi Workflow", Category: "Layanan & Jasa", Price: 750000, Currency: "IDR", IsFree: false, Rating: 5.0, Summary: "Bot layanan otomatis, webhook, scraping, dan scheduler.", TechStack: []string{"Telegram API", "Go", "Python"}, Featured: true},
	}
}

func (idx *SearchIndex) SyncFromCatalog() (int, string) {
	client := &http.Client{Timeout: 3 * time.Second}
	resp, err := client.Get(idx.catURL)
	if err != nil {
		idx.mu.Lock()
		if len(idx.docs) == 0 {
			idx.docs = defaultSeedDocs()
			idx.source = "seed-snapshot"
		}
		n := len(idx.docs)
		src := idx.source
		idx.mu.Unlock()
		return n, src
	}
	defer resp.Body.Close()

	var payload struct {
		Data []ProductDoc `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil || len(payload.Data) == 0 {
		idx.mu.Lock()
		if len(idx.docs) == 0 {
			idx.docs = defaultSeedDocs()
			idx.source = "seed-snapshot"
		}
		n := len(idx.docs)
		src := idx.source
		idx.mu.Unlock()
		return n, src
	}

	idx.mu.Lock()
	idx.docs = payload.Data
	idx.lastSync = time.Now().UTC()
	idx.source = "nestjs-catalog-live"
	idx.mu.Unlock()
	return len(payload.Data), "nestjs-catalog-live"
}

func (idx *SearchIndex) queryElasticsearch(dsl SearchQuery) ([]byte, error) {
	body, err := json.Marshal(dsl)
	if err != nil {
		return nil, err
	}
	client := &http.Client{Timeout: 1500 * time.Millisecond}
	url := strings.TrimRight(idx.esURL, "/") + "/" + idx.index + "/_search"
	req, err := http.NewRequest(http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return nil, io.EOF
	}
	return io.ReadAll(resp.Body)
}

func highlightSnippet(text, query string) string {
	if query == "" {
		return text
	}
	lowText := strings.ToLower(text)
	lowQ := strings.ToLower(query)
	pos := strings.Index(lowText, lowQ)
	if pos == -1 {
		return text
	}
	return text[:pos] + "<mark>" + text[pos:pos+len(query)] + "</mark>" + text[pos+len(query):]
}

func scoreDoc(d ProductDoc, q string) float64 {
	if q == "" {
		if d.Featured {
			return 2.0
		}
		return 1.0
	}
	ql := strings.ToLower(q)
	score := 0.0
	tokens := strings.Fields(ql)
	for _, tok := range tokens {
		if strings.Contains(strings.ToLower(d.Name), tok) {
			score += 5.0 // name^5 boost
		}
		if strings.Contains(strings.ToLower(d.Category), tok) {
			score += 2.5 // category^2.5 boost
		}
		if strings.Contains(strings.ToLower(d.Summary), tok) {
			score += 2.0 // summary^2 boost
		}
		for _, t := range d.TechStack {
			if strings.Contains(strings.ToLower(t), tok) {
				score += 3.0 // techStack^3 boost
			}
		}
	}
	return score
}

func (idx *SearchIndex) evaluateInMemory(q, category string, minPrice, maxPrice, minRating *float64, isFree *bool, sortMode string, page, size int) ([]SearchHit, int, []CategoryBucket, PriceStats) {
	idx.mu.RLock()
	docs := make([]ProductDoc, len(idx.docs))
	copy(docs, idx.docs)
	idx.mu.RUnlock()

	hits := make([]SearchHit, 0)
	catCounts := map[string]int{}
	stats := PriceStats{}
	sumPrice := 0.0

	for _, d := range docs {
		sc := scoreDoc(d, q)
		if q != "" && sc == 0 {
			continue
		}
		if category != "" && !strings.EqualFold(d.Category, category) {
			continue
		}
		if minPrice != nil && d.Price < *minPrice {
			continue
		}
		if maxPrice != nil && d.Price > *maxPrice {
			continue
		}
		if minRating != nil && d.Rating < *minRating {
			continue
		}
		if isFree != nil && d.IsFree != *isFree {
			continue
		}

		catCounts[d.Category]++
		if stats.Count == 0 || d.Price < stats.Min {
			stats.Min = d.Price
		}
		if stats.Count == 0 || d.Price > stats.Max {
			stats.Max = d.Price
		}
		stats.Count++
		sumPrice += d.Price

		hl := map[string][]string{}
		if q != "" {
			hl["name"] = []string{highlightSnippet(d.Name, q)}
			hl["summary"] = []string{highlightSnippet(d.Summary, q)}
		}
		hits = append(hits, SearchHit{Score: sc, Source: d, Highlights: hl})
	}
	if stats.Count > 0 {
		stats.Avg = sumPrice / float64(stats.Count)
	}

	sort.Slice(hits, func(i, j int) bool {
		switch sortMode {
		case "price_asc":
			return hits[i].Source.Price < hits[j].Source.Price
		case "price_desc":
			return hits[i].Source.Price > hits[j].Source.Price
		case "rating_desc":
			return hits[i].Source.Rating > hits[j].Source.Rating
		case "name_asc":
			return hits[i].Source.Name < hits[j].Source.Name
		default:
			if hits[i].Score == hits[j].Score {
				return hits[i].Source.Rating > hits[j].Source.Rating
			}
			return hits[i].Score > hits[j].Score
		}
	})

	buckets := make([]CategoryBucket, 0, len(catCounts))
	for k, v := range catCounts {
		buckets = append(buckets, CategoryBucket{Key: k, DocCount: v})
	}
	sort.Slice(buckets, func(i, j int) bool {
		if buckets[i].DocCount == buckets[j].DocCount {
			return buckets[i].Key < buckets[j].Key
		}
		return buckets[i].DocCount > buckets[j].DocCount
	})

	total := len(hits)
	start := (page - 1) * size
	if start >= total {
		return []SearchHit{}, total, buckets, stats
	}
	end := start + size
	if end > total {
		end = total
	}
	return hits[start:end], total, buckets, stats
}

func parseOptFloat(raw string) *float64 {
	if raw == "" {
		return nil
	}
	v, err := strconv.ParseFloat(raw, 64)
	if err != nil {
		return nil
	}
	return &v
}

func parseOptBool(raw string) *bool {
	if raw == "" {
		return nil
	}
	v, err := strconv.ParseBool(raw)
	if err != nil {
		return nil
	}
	return &v
}

func main() {
	esURL := os.Getenv("ELASTICSEARCH_URL")
	if esURL == "" {
		esURL = "http://localhost:9200"
	}
	catURL := os.Getenv("CATALOG_API_URL")
	if catURL == "" {
		catURL = "http://localhost:8201/api/v1/products"
	}
	indexName := os.Getenv("ELASTICSEARCH_INDEX")
	if indexName == "" {
		indexName = "compastian_products"
	}
	port := os.Getenv("PORT")
	if port == "" {
		port = "8503"
	}

	idx := &SearchIndex{
		esURL:  esURL,
		index:  indexName,
		catURL: catURL,
	}
	count, src := idx.SyncFromCatalog()
	log.Printf("[search-service] indexed %d docs (source=%s)", count, src)

	r := gin.Default()
	r.Use(func(c *gin.Context) {
		c.Header("Access-Control-Allow-Origin", "*")
		c.Header("Access-Control-Allow-Methods", "GET,POST,OPTIONS")
		c.Header("Access-Control-Allow-Headers", "Content-Type,X-Correlation-ID")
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
<title>Compastian Search DSL — Console (Go Gin)</title>
<link rel="icon" href="/brand/favicon.ico" sizes="any"/><link rel="icon" type="image/png" href="/brand/favicon-512.png"/><link rel="apple-touch-icon" href="/brand/apple-touch-icon.png"/>
<meta property="og:image" content="/brand/og-image.jpg"/><meta name="theme-color" content="#07090D"/>
<style>
body{margin:0;min-height:100vh;font-family:'Segoe UI',system-ui,sans-serif;background:#07090d;background-image:radial-gradient(900px 550px at 88% -8%,rgba(255,106,26,.15),transparent 62%);color:#f3f4f6}
.shell{max-width:1180px;margin:0 auto;padding:18px 16px 48px}.glass{background:linear-gradient(155deg,rgba(255,255,255,.065),rgba(255,255,255,.018));border:1px solid rgba(255,255,255,.12);border-radius:20px;padding:20px}
header{display:flex;align-items:center;justify-content:space-between;gap:12px;padding:12px 20px!important;border-radius:999px!important;margin-bottom:22px;flex-wrap:wrap}
.brand{display:flex;align-items:center;gap:10px;text-decoration:none;color:#fff;font-weight:800;font-size:14.5px;letter-spacing:.05em}.brand img{height:32px}
nav{display:flex;gap:12px;flex-wrap:wrap;align-items:center}nav a{color:#cbd5e1;text-decoration:none;font-size:13px}nav a:hover{color:#ff6a1a}
.btn{background:linear-gradient(180deg,#ff7a2f,#e8590c);color:#fff;border:0;border-radius:999px;padding:8px 15px;font-size:12.5px;font-weight:600;cursor:pointer;text-decoration:none}
input{background:#0b0e15;border:1px solid rgba(255,255,255,.15);color:#fff;border-radius:10px;padding:9px 12px;font-size:13px;flex:1;min-width:200px}
pre{background:#0b0e15;border:1px solid rgba(255,255,255,.08);border-radius:12px;padding:12px;overflow:auto;max-height:300px;font-size:11.5px;color:#cbd5e1}
</style></head><body><div class="shell">
<header class="glass"><a class="brand" href="/"><img src="/brand/logo-cg-dark-bg.png" alt="Compastian"/>COMPASTIAN <span style="font-weight:400;color:#9ca3af">SEARCH DSL</span></a>
<nav><a href="http://localhost:3000/" target="_blank">Marketfront ↗</a><a href="http://localhost:5173/" target="_blank">Command ↗</a><a href="http://localhost:8501/" target="_blank">Integration ↗</a><a href="http://localhost:8502/" target="_blank">Webhook ↗</a><a href="http://localhost:8201/" target="_blank">Catalog API ↗</a></nav></header>
<div style="font-family:monospace;font-size:11px;color:#ff6a1a;letter-spacing:.14em">GO GIN • ELASTICSEARCH QUERY DSL • FACETED SEARCH</div>
<h1 style="margin:6px 0 8px">High-Level Search Engine Console</h1>
<div class="glass" style="margin-top:16px">
<form id="f" style="display:flex;gap:8px;flex-wrap:wrap;margin-bottom:12px"><input id="q" placeholder="Cari produk (cth: bot, kasir, tvku, website)..."/><button class="btn" type="submit">Cari</button><button class="btn" type="button" id="re" style="background:rgba(255,255,255,.08);border:1px solid rgba(255,255,255,.2)">Reindex</button></form>
<div id="info" style="font-size:12px;color:#ffb020;margin-bottom:8px"></div>
<pre id="out">Ketik kata kunci lalu klik Cari...</pre>
</div></div><script>
const run=async(q)=>{const d=await (await fetch('/api/v1/search?q='+encodeURIComponent(q)+'&size=8')).json();document.getElementById('info').textContent='Total: '+(d.total??0)+' hits • Engine: '+(d.engine||'go-gin');document.getElementById('out').textContent=JSON.stringify(d,null,2);};
document.getElementById('f').onsubmit=(e)=>{e.preventDefault();run(document.getElementById('q').value);};
document.getElementById('re').onclick=async()=>{const d=await (await fetch('/api/v1/search/reindex',{method:'POST'})).json();document.getElementById('info').textContent='Reindexed: '+JSON.stringify(d);};
run('');
</script></body></html>`))
	})

	r.GET("/health/live", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{"status": "ok", "service": "search-service"})
	})
	r.GET("/health/ready", func(c *gin.Context) {
		idx.mu.RLock()
		n := len(idx.docs)
		s := idx.source
		idx.mu.RUnlock()
		c.JSON(http.StatusOK, gin.H{"status": "ready", "service": "search-service", "indexed": n, "source": s})
	})

	// High-level Elasticsearch DSL faceted search endpoint
	r.GET("/api/v1/search", func(c *gin.Context) {
		q := strings.TrimSpace(c.Query("q"))
		category := strings.TrimSpace(c.Query("category"))
		minPrice := parseOptFloat(c.Query("minPrice"))
		maxPrice := parseOptFloat(c.Query("maxPrice"))
		minRating := parseOptFloat(c.Query("minRating"))
		isFree := parseOptBool(c.Query("isFree"))
		sortMode := strings.TrimSpace(c.Query("sort"))
		page, _ := strconv.Atoi(c.DefaultQuery("page", "1"))
		size, _ := strconv.Atoi(c.DefaultQuery("size", "12"))

		builder := NewSearchQueryBuilder(page, size).
			MustMultiMatch(q, []string{"name^5", "techStack^3", "category^2.5", "summary^2"}, "AUTO").
			WithTermsAgg("categories", "category.keyword", 20).
			WithStatsAgg("price_stats", "price").
			WithHighlight("name", "summary")

		if category != "" {
			builder.FilterTerm("category.keyword", category)
		}
		if isFree != nil {
			builder.FilterTerm("isFree", *isFree)
		}
		builder.FilterRange("price", minPrice, maxPrice)
		builder.FilterRange("rating", minRating, nil)

		switch sortMode {
		case "price_asc":
			builder.SortBy("price", "asc")
		case "price_desc":
			builder.SortBy("price", "desc")
		case "rating_desc":
			builder.SortBy("rating", "desc")
		case "name_asc":
			builder.SortBy("name.keyword", "asc")
		default:
			builder.SortBy("_score", "desc").SortBy("rating", "desc")
		}

		dsl := builder.Build()

		if esRaw, err := idx.queryElasticsearch(dsl); err == nil {
			var esResp map[string]any
			if json.Unmarshal(esRaw, &esResp) == nil {
				c.JSON(http.StatusOK, gin.H{
					"engine":   "elasticsearch-live",
					"index":    idx.index,
					"dslQuery": dsl,
					"result":   esResp,
				})
				return
			}
		}

		hits, total, buckets, stats := idx.evaluateInMemory(q, category, minPrice, maxPrice, minRating, isFree, sortMode, page, size)
		c.JSON(http.StatusOK, gin.H{
			"engine":   "memory-dsl-fallback",
			"index":    idx.index,
			"total":    total,
			"page":     page,
			"size":     size,
			"hits":     hits,
			"facets":   gin.H{"categories": buckets, "price_stats": stats},
			"dslQuery": dsl,
		})
	})

	r.GET("/api/v1/search/facets", func(c *gin.Context) {
		_, total, buckets, stats := idx.evaluateInMemory("", "", nil, nil, nil, nil, "", 1, 50)
		c.JSON(http.StatusOK, gin.H{
			"total":      total,
			"categories": buckets,
			"priceStats": stats,
		})
	})

	r.POST("/api/v1/search/reindex", func(c *gin.Context) {
		n, s := idx.SyncFromCatalog()
		c.JSON(http.StatusOK, gin.H{"status": "reindexed", "count": n, "source": s})
	})

	log.Printf("[search-service] listening on :%s", port)
	_ = r.Run(":" + port)
}
