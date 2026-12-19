package provider

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// Model is a single model returned by an OpenAI-compatible provider's
// /models endpoint, enriched with the pricing and context information
// this tool cares about. Nil pointers mean the information was not provided.
type Model struct {
	ID             string
	Raw            map[string]interface{}
	CanonicalName  string // e.g., "deepseek-v4.1-flash-1214" (Requesty aggregator)

	InputCostPerToken      *float64 // per token
	OutputCostPerToken     *float64 // per token
	CacheReadCostPerToken  *float64 // per token
	CacheWriteCostPerToken *float64 // per token
	ContextWindow          *int     // max input tokens
	MaxOutputTokens        *int
}

// Options control how provider model entries are interpreted.
type Options struct {
	// Field overrides as JSON key paths (dotted, e.g. "pricing.prompt").
	// When empty, built-in candidate paths are tried.
	InputField      string
	OutputField     string
	CacheReadField  string
	CacheWriteField string
	ContextField    string
	MaxOutputField  string

	// Currency selects the price currency when a provider publishes prices
	// in multiple currencies. Defaults to "USD".
	Currency string

	// PriceUnit specifies the unit of prices returned by the provider API.
	// "token" = per token (default), "1m" = per 1M tokens.
	// This affects how Novita-style price_per_m_decimal fields are interpreted.
	PriceUnit string
}

// List fetches the model list from an OpenAI-compatible provider and
// extracts pricing + context info from each entry.
func List(modelsURL, apiKey string, opts Options) ([]Model, error) {
	req, err := http.NewRequest("GET", modelsURL, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+apiKey)
	req.Header.Set("Accept", "application/json")

	client := &http.Client{Timeout: 30 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("failed to fetch models: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		body, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf("API error (status %d): %s", resp.StatusCode, string(body))
	}

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("failed to read response body: %w", err)
	}

	rawList, err := extractModelList(body)
	if err != nil {
		return nil, err
	}

		models := make([]Model, 0, len(rawList))
		for _, raw := range rawList {
			m := Model{ID: "", Raw: raw}
			if id, ok := raw["id"].(string); ok {
				m.ID = id
			}
		if cn, ok := raw["model_canonical_name"].(string); ok {
			m.CanonicalName = cn
		}
		if cs, ok := raw["canonical_slug"].(string); ok {
			m.CanonicalName = cs
		}
			m.extractPricing(raw, opts)
			m.extractContext(raw, opts)
			models = append(models, m)
		}
	return models, nil
}

// extractModelList accepts either {"data": [...]} or a bare [...] array.
func extractModelList(body []byte) ([]map[string]interface{}, error) {
	var wrapped struct {
		Data []map[string]interface{} `json:"data"`
	}
	if err := json.Unmarshal(body, &wrapped); err == nil && len(wrapped.Data) > 0 {
		return wrapped.Data, nil
	}

	var list []map[string]interface{}
	if err := json.Unmarshal(body, &list); err != nil {
		return nil, fmt.Errorf("failed to unmarshal models response: %w", err)
	}
	return list, nil
}

// getNested walks a dotted/nested key path (e.g. "pricing.prompt") and
// returns the value if present.
func getNested(raw map[string]interface{}, keys ...string) (interface{}, bool) {
	var current interface{} = raw
	for _, k := range keys {
		m, ok := current.(map[string]interface{})
		if !ok {
			return nil, false
		}
		current, ok = m[k]
		if !ok {
			return nil, false
		}
	}
	return current, true
}

// toFloat converts a JSON number or numeric string to float64.
func toFloat(v interface{}) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, true
	case float32:
		return float64(n), true
	case int:
		return float64(n), true
	case int64:
		return float64(n), true
	case json.Number:
		f, err := n.Float64()
		return f, err == nil
	case string:
		s := strings.TrimSpace(n)
		if s == "" {
			return 0, false
		}
		f, err := strconv.ParseFloat(s, 64)
		return f, err == nil
	}
	return 0, false
}

// toInt converts a JSON number or numeric string to int.
func toInt(v interface{}) (int, bool) {
	switch n := v.(type) {
	case float64:
		return int(n), true
	case int:
		return n, true
	case int64:
		return int(n), true
	case json.Number:
		f, err := n.Int64()
		return int(f), err == nil
	case string:
		s := strings.TrimSpace(n)
		if f, err := strconv.ParseFloat(s, 64); err == nil {
			return int(f), true
		}
		return 0, false
	}
	return 0, false
}

// pickFloat tries several candidate key paths and returns the first value
// that parses as a number.
func pickFloat(raw map[string]interface{}, candidates [][]string) (float64, bool) {
	for _, keys := range candidates {
		if v, ok := getNested(raw, keys...); ok {
			if f, ok := toFloat(v); ok {
				return f, true
			}
		}
	}
	return 0, false
}

func pickFloatPtr(raw map[string]interface{}, candidates [][]string) *float64 {
	if f, ok := pickFloat(raw, candidates); ok {
		v := f
		return &v
	}
	return nil
}

// pickFloatPerMillionPtr tries candidate paths that represent prices per
// million tokens and converts to per-token prices (divides by 1_000_000).
// pickFloatRawPtr tries candidate paths and returns the raw float value
// without any unit conversion.
func pickFloatRawPtr(raw map[string]interface{}, candidates [][]string) *float64 {
	if f, ok := pickFloat(raw, candidates); ok {
		v := f
		return &v
	}
	return nil
}

// pickInt tries several candidate key paths and returns the first value that
// parses as an integer.
func pickInt(raw map[string]interface{}, candidates [][]string) (int, bool) {
	for _, keys := range candidates {
		if v, ok := getNested(raw, keys...); ok {
			if n, ok := toInt(v); ok {
				return n, true
			}
		}
	}
	return 0, false
}

func pickIntPtr(raw map[string]interface{}, candidates [][]string) *int {
	if n, ok := pickInt(raw, candidates); ok {
		v := n
		return &v
	}
	return nil
}

// fieldCandidates returns [split(override)] when an override path is given,
// otherwise the built-in candidates.
func fieldCandidates(override string, fallback [][]string) [][]string {
	if override != "" {
		return [][]string{strings.Split(override, ".")}
	}
	return fallback
}

func (m *Model) extractPricing(raw map[string]interface{}, opts Options) {
	currency := strings.ToUpper(strings.TrimSpace(opts.Currency))
	if currency == "" {
		currency = "USD"
	}
	priceUnit := strings.ToLower(strings.TrimSpace(opts.PriceUnit))
	if priceUnit == "" {
		priceUnit = "token"
	}

	// Structured modalities pricing (e.g. Lyceum):
	//   input_modalities[].pricing[] / output_modalities[].pricing[]
	//   entries have meter, unit_price (string) and currency.
	in, out, cr, cw := extractModalityPricing(raw, currency)
	m.InputCostPerToken = in
	m.OutputCostPerToken = out
	m.CacheReadCostPerToken = cr
	m.CacheWriteCostPerToken = cw

	// Helper to convert per-million to per-token if needed.
	convertIfPerMillion := func(v *float64, isPerMillion bool) *float64 {
		if v == nil {
			return nil
		}
		if isPerMillion && priceUnit == "token" {
			val := *v / 1_000_000.0
			return &val
		}
		return v
	}

	// Flat-field fallbacks / explicit overrides.
	// Standard fields (provider-native unit, controlled by PriceUnit).
	if m.InputCostPerToken == nil {
		m.InputCostPerToken = pickFloatPtr(raw, fieldCandidates(opts.InputField, [][]string{
			{"pricing", "prompt"}, {"pricing", "input"}, {"metadata", "pricing", "input_tokens"}, {"input_cost_per_token"}, {"input_cost"},
			{"input_price"},
		}))
	}
	// Novita-style per-million fields (always per-million dollars).
	if m.InputCostPerToken == nil {
		m.InputCostPerToken = convertIfPerMillion(pickFloatRawPtr(raw, [][]string{
			{"pricing", "prompt", "price_per_m_decimal"}, {"pricing", "prompt", "price_per_m"},
			{"input_token_price_per_m"},
		}), true)
	}

	if m.OutputCostPerToken == nil {
		m.OutputCostPerToken = pickFloatPtr(raw, fieldCandidates(opts.OutputField, [][]string{
			{"pricing", "completion"}, {"pricing", "output"}, {"metadata", "pricing", "output_tokens"}, {"output_cost_per_token"}, {"output_cost"},
			{"output_price"},
		}))
	}
	if m.OutputCostPerToken == nil {
		m.OutputCostPerToken = convertIfPerMillion(pickFloatRawPtr(raw, [][]string{
			{"pricing", "completion", "price_per_m_decimal"}, {"pricing", "completion", "price_per_m"},
			{"output_token_price_per_m"},
		}), true)
	}

	if m.CacheReadCostPerToken == nil {
		m.CacheReadCostPerToken = pickFloatPtr(raw, fieldCandidates(opts.CacheReadField, [][]string{
			{"metadata", "pricing", "cache_read_tokens"}, {"cache_read_input_token_cost"}, {"cache_read_input_cost_per_token"}, {"pricing", "cache_read"}, {"pricing", "input_cache_read"}, {"pricing", "input_cache_reads"},
			{"cached_price"},
		}))
	}
	if m.CacheReadCostPerToken == nil {
		m.CacheReadCostPerToken = convertIfPerMillion(pickFloatRawPtr(raw, [][]string{
			{"pricing", "input_cache_read", "price_per_m_decimal"}, {"pricing", "input_cache_read", "price_per_m"},
		}), true)
	}

	if m.CacheWriteCostPerToken == nil {
		m.CacheWriteCostPerToken = pickFloatPtr(raw, fieldCandidates(opts.CacheWriteField, [][]string{
			{"cache_creation_input_token_cost"}, {"cache_creation_input_cost_per_token"}, {"cache_write_input_token_cost"}, {"pricing", "cache_write"}, {"pricing", "input_cache_writes"},
		}))
	}
	if m.CacheWriteCostPerToken == nil {
		m.CacheWriteCostPerToken = convertIfPerMillion(pickFloatRawPtr(raw, [][]string{
			{"pricing", "cache_write", "price_per_m_decimal"}, {"pricing", "cache_write", "price_per_m"},
		}), true)
	}
}

// extractModalityPricing parses Lyceum-style modality pricing arrays.
func extractModalityPricing(raw map[string]interface{}, currency string) (in, out, cr, cw *float64) {
	for _, section := range []string{"input_modalities", "output_modalities"} {
		arr, ok := raw[section].([]interface{})
		if !ok {
			continue
		}
		for _, item := range arr {
			obj, ok := item.(map[string]interface{})
			if !ok {
				continue
			}
			pricing, ok := obj["pricing"].([]interface{})
			if !ok {
				continue
			}
			for _, p := range pricing {
				pobj, ok := p.(map[string]interface{})
				if !ok {
					continue
				}
				if cur, _ := pobj["currency"].(string); cur != "" && !strings.EqualFold(cur, currency) {
					continue
				}
				meter, _ := pobj["meter"].(string)
				price, ok := parseUnitPrice(pobj)
				if !ok {
					continue
				}
				v := price
				switch classifyMeter(meter) {
				case "input":
					if in == nil {
						in = &v
					}
				case "output":
					if out == nil {
						out = &v
					}
				case "cache_read":
					if cr == nil {
						cr = &v
					}
				case "cache_write":
					if cw == nil {
						cw = &v
					}
				}
			}
		}
	}
	return in, out, cr, cw
}

func parseUnitPrice(obj map[string]interface{}) (float64, bool) {
	for _, key := range []string{"unit_price", "price", "amount"} {
		if v, ok := obj[key]; ok {
			if f, ok := toFloat(v); ok {
				return f, true
			}
		}
	}
	return 0, false
}

// classifyMeter maps a pricing meter name to a cost category.
func classifyMeter(meter string) string {
	m := strings.ToLower(meter)
	if m == "" {
		return ""
	}
	switch {
	case strings.Contains(m, "cache") && (strings.Contains(m, "creation") || strings.Contains(m, "write")):
		return "cache_write"
	case strings.Contains(m, "cached") || strings.Contains(m, "cache_read") || (strings.Contains(m, "cache") && strings.Contains(m, "read")):
		return "cache_read"
	case strings.Contains(m, "completion") || strings.Contains(m, "output"):
		return "output"
	case strings.Contains(m, "prompt") || strings.Contains(m, "input"):
		return "input"
	}
	return ""
}

func (m *Model) extractContext(raw map[string]interface{}, opts Options) {
	m.ContextWindow = pickIntPtr(raw, fieldCandidates(opts.ContextField, [][]string{
		{"context_window"}, {"context_length"}, {"max_input_tokens"}, {"max_tokens"},
		{"metadata", "context_length"}, {"metadata", "context_window"}, {"metadata", "max_input_tokens"},
		{"context_size"},
	}))
	m.MaxOutputTokens = pickIntPtr(raw, fieldCandidates(opts.MaxOutputField, [][]string{
		{"max_output_tokens"}, {"max_output_length"}, {"max_completion_tokens"},
		{"metadata", "max_output_tokens"}, {"metadata", "max_output_length"},
		{"top_provider", "max_completion_tokens"},
	}))
}

// APIBase derives a LiteLLM-compatible api_base from a provider models URL by
// stripping a trailing /models segment.
func APIBase(modelsURL string) string {
	u := strings.TrimRight(modelsURL, "/")
	if strings.HasSuffix(u, "/models") {
		u = strings.TrimSuffix(u, "/models")
	}
	return u
}
