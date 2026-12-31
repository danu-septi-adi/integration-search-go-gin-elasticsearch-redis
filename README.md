# Compastian Group — Integration, Webhook & Search Suite (Go Gin + Elasticsearch + Redis)

**[English](./README.md) · [Bahasa Indonesia](./README.id.md)**

![Go](https://img.shields.io/badge/Go-Gin%20v1.13-00ADD8?logo=go&logoColor=white)
![Elasticsearch](https://img.shields.io/badge/Elasticsearch-8.x%20Query%20DSL-005571?logo=elasticsearch&logoColor=white)
![Redis](https://img.shields.io/badge/Redis-7%20Idempotency-DC382D?logo=redis&logoColor=white)
![Docker](https://img.shields.io/badge/Docker-Multi--Stage-2496ED?logo=docker&logoColor=white)
![License](https://img.shields.io/badge/License-MIT-green)

High-performance Go Gin microservice suite bridging **WordPress Company Profile**, **Next.js Marketfront**, **NestJS Product Catalog**, **Laravel HR/CRM**, and **Elasticsearch** using a **typed high-level Elasticsearch Query DSL builder**, **constant-time HMAC-SHA256 verification**, **replay-window protection**, and **TTL idempotency deduplication**.

---

## Screenshots (Search DSL Console • `http://localhost:8503/`)

| Desktop (`1440×900`) | Laptop (`1024×768`) |
| :---: | :---: |
| ![Desktop](./docs/screenshots/desktop.jpg) | ![Laptop](./docs/screenshots/laptop.jpg) |
| **Tablet (`768×1024`)** | **Mobile (`390×844` • `0px` Overflow)** |
| ![Tablet](./docs/screenshots/tablet.jpg) | ![Mobile](./docs/screenshots/mobile.jpg) |

---

## Services

| Service | Port | Key Capabilities |
|---|---|---|
| `integration/` | `8501` | WordPress form ingress (`contact`, `partnership`, `career`), CORS, HMAC verification, `X-Correlation-ID` propagation & routing to Laravel HR/CRM |
| `webhook/` | `8502` | External webhook ingress, CORS, constant-time `HMAC-SHA256` (`hmac.Equal`), 5-min timestamp replay guard, 24h idempotency dedup & Dead-Letter Queue (DLQ) |
| `search/` | `8503` | **Fluent high-level Elasticsearch Query DSL builder** (`search/dsl.go`), CORS, boosted `multi_match` (`AUTO` fuzziness), `term`/`range` filters, `terms`/`stats` facet aggregations, highlights & live NestJS catalog reindex |

---

## Business Process Flow

```mermaid
flowchart LR
    WP["WordPress Forms<br/>(Contact / Career / Partner)"] -->|"HMAC-SHA256 Webhook"| INT["Go Gin Integration (:8501)"]
    EXT["External Providers<br/>(Payment / Courier / Git)"] -->|"Signed Payload + Idempotency Key"| WH["Go Gin Webhook (:8502)"]
    INT --> HR["Laravel HR (:8103)"]
    INT --> CRM["Laravel CRM (:8104)"]
    WH -->|"Malformed JSON"| DLQ[("Dead-Letter Queue")]
    WH -->|"Accepted"| EVT["Downstream Event Bus"]
    USER(["Marketfront / Buyer"]) -->|"GET /api/v1/search"| SRCH["Go Gin Search (:8503)"]
    SRCH --> ES[("Elasticsearch 8.x<br/>(or Memory DSL Fallback)")]
    Nest["NestJS Catalog (:8201)"] -->|"Sync / Reindex"| SRCH
```

### System Data Handling Workflow

```mermaid
sequenceDiagram
    actor Client as Marketfront / WordPress
    participant SRCH as Search Service (:8503)
    participant DSL as High-Level DSL Builder (dsl.go)
    participant ES as Elasticsearch 8.x
    participant Nest as NestJS Catalog (:8201)
    participant WH as Webhook Service (:8502)

    Client->>SRCH: GET /api/v1/search?q=website&category=Layanan&maxPrice=2000000&sort=rating_desc
    SRCH->>DSL: NewSearchQueryBuilder().MustMultiMatch().FilterTerm().FilterRange().WithTermsAgg().WithStatsAgg()
    DSL-->>SRCH: Typed Bool Query DSL JSON
    alt Elasticsearch Reachable
        SRCH->>ES: POST /compastian_products/_search (DSL JSON)
        ES-->>SRCH: Scored Hits + Aggregations + Highlights
    else Fallback Mode
        SRCH->>SRCH: Evaluate Boosted Score, Facets & Highlights in Memory
    end
    SRCH-->>Client: 200 OK { engine, total, hits, facets, dslQuery }

    Client->>SRCH: POST /api/v1/search/reindex
    SRCH->>Nest: GET /api/v1/products
    Nest-->>SRCH: Live 11 Products & Services

    Client->>WH: POST /api/v1/webhooks/payment (X-Compastian-Signature, X-Idempotency-Key)
    WH->>WH: Verify 5m Replay Window + Constant-Time HMAC-SHA256
    WH->>WH: Check 24h Idempotency TTL Store
    WH-->>Client: 202 Accepted (or 200 Duplicate / 401 Rejected / DLQ)
```

---

## High-Level Query DSL Example (`search/dsl.go`)

```go
dsl := NewSearchQueryBuilder(page, size).
    MustMultiMatch(q, []string{"name^5", "techStack^3", "category^2.5", "summary^2"}, "AUTO").
    FilterTerm("category.keyword", category).
    FilterRange("price", minPrice, maxPrice).
    FilterRange("rating", minRating, nil).
    WithTermsAgg("categories", "category.keyword", 20).
    WithStatsAgg("price_stats", "price").
    WithHighlight("name", "summary").
    SortBy("_score", "desc").
    SortBy("rating", "desc").
    Build()
```

---

## Setup Tutorial

### Option A — With Docker (Recommended)

**Prerequisites:** Docker Desktop / Docker Engine + Compose v2.

```bash
# 1. Clone repo
git clone https://github.com/danu-septi-adi/integration-search-go-gin-elasticsearch-redis.git
cd integration-search-go-gin-elasticsearch-redis

# 2. Create shared ecosystem network (once)
docker network create compastian_mesh

# 3. Build and start all 3 Go Gin services (8501–8503)
docker compose up -d --build
```

### Option B — Without Docker (Local Go)

**Prerequisites:** Go `1.22+` (Elasticsearch & Redis optional — runs cleanly with in-memory DSL evaluator & TTL dedup store).

```powershell
# Search API (port 8503) — syncs live from NestJS :8201
cd search
go mod download
go run .

# Webhook Service (port 8502)
cd ..\webhook
go mod download
go run .

# Integration API (port 8501)
cd ..\integration
go mod download
go run .
```

### Quick Test
- `http://localhost:8503/api/v1/search?q=website&maxPrice=2000000`
- `http://localhost:8503/api/v1/search/facets`
- `http://localhost:8501/health/ready` • `http://localhost:8502/health/ready`

## License

Released under the **[MIT License](./LICENSE)** © 2026 **Danu Septi Adi (Compastian Group)**.
