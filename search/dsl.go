package main

// High-level typed Elasticsearch Query DSL builder for Compastian Search Service.
// Produces clean, composable Bool / MultiMatch / Range / Term / Aggregation / Highlight
// JSON payloads that run directly against Elasticsearch 8.x or our in-memory DSL evaluator.

type SearchQuery struct {
	From      int                     `json:"from"`
	Size      int                     `json:"size"`
	Query     BoolQueryWrapper        `json:"query"`
	Sort      []map[string]SortOption `json:"sort,omitempty"`
	Aggs      map[string]any          `json:"aggs,omitempty"`
	Highlight *HighlightConfig        `json:"highlight,omitempty"`
}

type BoolQueryWrapper struct {
	Bool BoolQuery `json:"bool"`
}

type BoolQuery struct {
	Must   []map[string]any `json:"must,omitempty"`
	Filter []map[string]any `json:"filter,omitempty"`
}

type SortOption struct {
	Order string `json:"order"`
}

type HighlightConfig struct {
	PreTags  []string                  `json:"pre_tags"`
	PostTags []string                  `json:"post_tags"`
	Fields   map[string]map[string]any `json:"fields"`
}

type SearchQueryBuilder struct {
	q SearchQuery
}

func NewSearchQueryBuilder(page, size int) *SearchQueryBuilder {
	if page < 1 {
		page = 1
	}
	if size < 1 || size > 50 {
		size = 12
	}
	return &SearchQueryBuilder{
		q: SearchQuery{
			From: (page - 1) * size,
			Size: size,
			Aggs: map[string]any{},
		},
	}
}

func (b *SearchQueryBuilder) MustMultiMatch(text string, fields []string, fuzziness string) *SearchQueryBuilder {
	if text == "" {
		b.q.Query.Bool.Must = append(b.q.Query.Bool.Must, map[string]any{
			"match_all": map[string]any{},
		})
		return b
	}
	b.q.Query.Bool.Must = append(b.q.Query.Bool.Must, map[string]any{
		"multi_match": map[string]any{
			"query":     text,
			"fields":    fields,
			"type":      "best_fields",
			"fuzziness": fuzziness,
			"operator":  "or",
		},
	})
	return b
}

func (b *SearchQueryBuilder) FilterTerm(field string, value any) *SearchQueryBuilder {
	b.q.Query.Bool.Filter = append(b.q.Query.Bool.Filter, map[string]any{
		"term": map[string]any{field: value},
	})
	return b
}

func (b *SearchQueryBuilder) FilterRange(field string, gte, lte *float64) *SearchQueryBuilder {
	bounds := map[string]any{}
	if gte != nil {
		bounds["gte"] = *gte
	}
	if lte != nil {
		bounds["lte"] = *lte
	}
	if len(bounds) > 0 {
		b.q.Query.Bool.Filter = append(b.q.Query.Bool.Filter, map[string]any{
			"range": map[string]any{field: bounds},
		})
	}
	return b
}

func (b *SearchQueryBuilder) SortBy(field, order string) *SearchQueryBuilder {
	if order != "asc" && order != "desc" {
		order = "desc"
	}
	b.q.Sort = append(b.q.Sort, map[string]SortOption{
		field: {Order: order},
	})
	return b
}

func (b *SearchQueryBuilder) WithTermsAgg(name, field string, size int) *SearchQueryBuilder {
	b.q.Aggs[name] = map[string]any{
		"terms": map[string]any{
			"field": field,
			"size":  size,
		},
	}
	return b
}

func (b *SearchQueryBuilder) WithStatsAgg(name, field string) *SearchQueryBuilder {
	b.q.Aggs[name] = map[string]any{
		"stats": map[string]any{
			"field": field,
		},
	}
	return b
}

func (b *SearchQueryBuilder) WithHighlight(fields ...string) *SearchQueryBuilder {
	fm := map[string]map[string]any{}
	for _, f := range fields {
		fm[f] = map[string]any{}
	}
	b.q.Highlight = &HighlightConfig{
		PreTags:  []string{"<mark>"},
		PostTags: []string{"</mark>"},
		Fields:   fm,
	}
	return b
}

func (b *SearchQueryBuilder) Build() SearchQuery {
	if len(b.q.Query.Bool.Must) == 0 {
		b.q.Query.Bool.Must = []map[string]any{{"match_all": map[string]any{}}}
	}
	return b.q
}
