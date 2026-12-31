# Compastian Group — Integration, Webhook & Search Suite (Go Gin)

**[English](./README.md) · [Bahasa Indonesia](./README.id.md)**

Tiga service Go Gin untuk menjembatani WordPress, Marketfront, NestJS Catalog, Laravel HR/CRM, dan Elasticsearch: `integration` (`:8501`), `webhook` (`:8502`), dan `search` (`:8503`). Ketiganya kini memiliki console UI sederhana dengan logo resmi `/brand/*`.

## Tampilan Search DSL Console (4 Viewport • `overflow=0px`)

| Desktop (`1440×900`) | Laptop (`1024×768`) |
| :---: | :---: |
| ![Desktop](./docs/screenshots/desktop.jpg) | ![Laptop](./docs/screenshots/laptop.jpg) |
| **Tablet (`768×1024`)** | **Mobile (`390×844` • `0px` Overflow)** |
| ![Tablet](./docs/screenshots/tablet.jpg) | ![Mobile](./docs/screenshots/mobile.jpg) |

## Daftar Service

- **`integration` (`:8501`):** Menerima form dari WordPress (`contact`, `partnership`, `career`), cek signature HMAC-SHA256, dan mencatat antrean event.
- **`webhook` (`:8502`):** Verifikasi HMAC constant-time (`hmac.Equal`), batas replay timestamp 5 menit, deduplikasi idempotency 24 jam, dan DLQ.
- **`search` (`:8503`):** Query DSL Elasticsearch (`search/dsl.go`) dengan `multi_match`, filter rentang, agregasi facet, highlight, dan endpoint `POST /api/v1/search/reindex` dari NestJS.

## Cara Menjalankan

### Opsi A — Dengan Docker
```bash
git clone https://github.com/danu-septi-adi/integration-search-go-gin-elasticsearch-redis.git
cd integration-search-go-gin-elasticsearch-redis
docker network create compastian_mesh
docker compose up -d --build
```

### Opsi B — Tanpa Docker (Go 1.22+)
```bash
git clone https://github.com/danu-septi-adi/integration-search-go-gin-elasticsearch-redis.git
cd integration-search-go-gin-elasticsearch-redis/search
go build -o bin/search.exe .
./bin/search.exe
```

## Lisensi
MIT License © 2026 **Danu Septi Adi (Compastian Group)**.
