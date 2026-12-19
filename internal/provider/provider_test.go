package provider

import "testing"

func TestExtractPricingModalityLyceum(t *testing.T) {
	raw := map[string]interface{}{
		"id": "deepseek/deepseek-v4.1-flash-1214",
		"input_modalities": []interface{}{
			map[string]interface{}{
				"type": "text",
				"pricing": []interface{}{
					map[string]interface{}{"meter": "serverless_inference_cached_prompt_tokens", "unit_price": "0.00000003", "currency": "EUR"},
					map[string]interface{}{"meter": "serverless_inference_cached_prompt_tokens", "unit_price": "0.000000033", "currency": "USD"},
					map[string]interface{}{"meter": "serverless_inference_prompt_tokens", "unit_price": "0.0000003", "currency": "EUR"},
					map[string]interface{}{"meter": "serverless_inference_prompt_tokens", "unit_price": "0.00000033", "currency": "USD"},
				},
			},
			map[string]interface{}{"type": "image"},
		},
		"output_modalities": []interface{}{
			map[string]interface{}{
				"type": "text",
				"pricing": []interface{}{
					map[string]interface{}{"meter": "serverless_inference_completion_tokens", "unit_price": "0.0000012", "currency": "EUR"},
					map[string]interface{}{"meter": "serverless_inference_completion_tokens", "unit_price": "0.0000013", "currency": "USD"},
				},
			},
		},
	}

	m := Model{}
	m.extractPricing(raw, Options{Currency: "USD"})
	if m.InputCostPerToken == nil || *m.InputCostPerToken != 0.00000033 {
		t.Fatalf("unexpected input cost: %v", m.InputCostPerToken)
	}
	if m.OutputCostPerToken == nil || *m.OutputCostPerToken != 0.0000013 {
		t.Fatalf("unexpected output cost: %v", m.OutputCostPerToken)
	}
	if m.CacheReadCostPerToken == nil || *m.CacheReadCostPerToken != 0.000000033 {
		t.Fatalf("unexpected cache read cost: %v", m.CacheReadCostPerToken)
	}
	if m.CacheWriteCostPerToken != nil {
		t.Fatalf("expected no cache write cost, got %v", *m.CacheWriteCostPerToken)
	}
}

func TestExtractPricingModalityEUR(t *testing.T) {
	raw := map[string]interface{}{
		"input_modalities": []interface{}{
			map[string]interface{}{
				"pricing": []interface{}{
					map[string]interface{}{"meter": "serverless_inference_prompt_tokens", "unit_price": "0.0000003", "currency": "EUR"},
					map[string]interface{}{"meter": "serverless_inference_prompt_tokens", "unit_price": "0.00000033", "currency": "USD"},
				},
			},
		},
	}
	m := Model{}
	m.extractPricing(raw, Options{Currency: "EUR"})
	if m.InputCostPerToken == nil || *m.InputCostPerToken != 0.0000003 {
		t.Fatalf("unexpected input cost: %v", m.InputCostPerToken)
	}
}

func TestExtractPricingIgnoresImageMeters(t *testing.T) {
	raw := map[string]interface{}{
		"output_modalities": []interface{}{
			map[string]interface{}{
				"type": "image",
				"pricing": []interface{}{
					map[string]interface{}{"meter": "serverless_image_inference", "unit_price": "0.03", "currency": "USD"},
				},
			},
		},
	}
	m := Model{}
	m.extractPricing(raw, Options{})
	if m.InputCostPerToken != nil || m.OutputCostPerToken != nil {
		t.Fatalf("expected no token pricing for image meter")
	}
}

func TestExtractPricingOpenRouterStyle(t *testing.T) {
	m := Model{}
	m.extractPricing(map[string]interface{}{
		"id":      "gpt-4o",
		"pricing": map[string]interface{}{"prompt": 1.5e-07, "completion": 6.0e-07},
	}, Options{})
	if m.InputCostPerToken == nil || *m.InputCostPerToken != 1.5e-07 {
		t.Fatalf("unexpected input cost: %v", m.InputCostPerToken)
	}
	if m.OutputCostPerToken == nil || *m.OutputCostPerToken != 6.0e-07 {
		t.Fatalf("unexpected output cost: %v", m.OutputCostPerToken)
	}
}

func TestExtractPricingDirectFields(t *testing.T) {
	m := Model{}
	m.extractPricing(map[string]interface{}{
		"id":                    "claude-3",
		"input_cost_per_token":  0.0000008,
		"output_cost_per_token": 0.000004,
	}, Options{})
	if m.InputCostPerToken == nil || *m.InputCostPerToken != 0.0000008 {
		t.Fatalf("unexpected input cost: %v", m.InputCostPerToken)
	}
	if m.OutputCostPerToken == nil || *m.OutputCostPerToken != 0.000004 {
		t.Fatalf("unexpected output cost: %v", m.OutputCostPerToken)
	}
}

func TestExtractPricingOverrideField(t *testing.T) {
	m := Model{}
	m.extractPricing(map[string]interface{}{
		"id":   "x",
		"cost": map[string]interface{}{"in": 0.5},
	}, Options{InputField: "cost.in"})
	if m.InputCostPerToken == nil || *m.InputCostPerToken != 0.5 {
		t.Fatalf("unexpected input cost with override: %v", m.InputCostPerToken)
	}
}

func TestExtractContextAndMaxOutput(t *testing.T) {
	m := Model{}
	m.extractContext(map[string]interface{}{
		"id":                "x",
		"context_length":    1048576,
		"max_output_tokens": 131072,
	}, Options{})
	if m.ContextWindow == nil || *m.ContextWindow != 1048576 {
		t.Fatalf("unexpected context: %v", m.ContextWindow)
	}
	if m.MaxOutputTokens == nil || *m.MaxOutputTokens != 131072 {
		t.Fatalf("unexpected max output: %v", m.MaxOutputTokens)
	}
}

func TestExtractContextOverrideField(t *testing.T) {
	m := Model{}
	m.extractContext(map[string]interface{}{"id": "x", "limits": map[string]interface{}{"ctx": 32000}}, Options{ContextField: "limits.ctx"})
	if m.ContextWindow == nil || *m.ContextWindow != 32000 {
		t.Fatalf("unexpected context with override: %v", m.ContextWindow)
	}
}

func TestExtractPricingAndContextDeepInfra(t *testing.T) {
	raw := map[string]interface{}{
		"id": "deepseek-ai/DeepSeek-V4.1-Flash-1214",
		"metadata": map[string]interface{}{
			"context_length": 1048576,
			"max_tokens":     1048576,
			"pricing": map[string]interface{}{
				"input_tokens":      0.2,
				"output_tokens":     0.6,
				"cache_read_tokens": 0.006,
			},
		},
	}
	m := Model{}
	m.extractPricing(raw, Options{})
	m.extractContext(raw, Options{})

	if m.InputCostPerToken == nil || *m.InputCostPerToken != 0.2 {
		t.Fatalf("unexpected input cost: %v", m.InputCostPerToken)
	}
	if m.OutputCostPerToken == nil || *m.OutputCostPerToken != 0.6 {
		t.Fatalf("unexpected output cost: %v", m.OutputCostPerToken)
	}
	if m.CacheReadCostPerToken == nil || *m.CacheReadCostPerToken != 0.006 {
		t.Fatalf("unexpected cache read cost: %v", m.CacheReadCostPerToken)
	}
	if m.ContextWindow == nil || *m.ContextWindow != 1048576 {
		t.Fatalf("unexpected context: %v", m.ContextWindow)
	}
	if m.MaxOutputTokens != nil {
		t.Fatalf("metadata.max_tokens mirrors context_length and must not be used as max output, got %v", *m.MaxOutputTokens)
	}
}

func TestExtractPricingOVHcloudStyle(t *testing.T) {
	m := Model{}
	m.extractPricing(map[string]interface{}{
		"id": "DeepSeek-V4.1-Flash-1017",
		"pricing": map[string]interface{}{
			"currency_unit":        "USD",
			"completion":           "0.00000125",
			"image":                "0",
			"prompt":               "0.00000031",
			"request":              "0",
			"input_cache_reads":    "0.0000001",
			"input_cache_writes":   "0.0000002",
		},
	}, Options{Currency: "USD", PriceUnit: "token"})
	if m.InputCostPerToken == nil || *m.InputCostPerToken != 0.00000031 {
		t.Fatalf("unexpected input cost: %v", m.InputCostPerToken)
	}
	if m.OutputCostPerToken == nil || *m.OutputCostPerToken != 0.00000125 {
		t.Fatalf("unexpected output cost: %v", m.OutputCostPerToken)
	}
	if m.CacheReadCostPerToken == nil || *m.CacheReadCostPerToken != 0.0000001 {
		t.Fatalf("unexpected cache read cost: %v", m.CacheReadCostPerToken)
	}
	if m.CacheWriteCostPerToken == nil || *m.CacheWriteCostPerToken != 0.0000002 {
		t.Fatalf("unexpected cache write cost: %v", m.CacheWriteCostPerToken)
	}
}

func TestExtractContextOVHcloudStyle(t *testing.T) {
	m := Model{}
	m.extractContext(map[string]interface{}{
		"id":               "DeepSeek-V4.1-Flash-1017",
		"context_length":   1048576,
		"max_completion_tokens": 262144,
	}, Options{})
	if m.ContextWindow == nil || *m.ContextWindow != 1048576 {
		t.Fatalf("unexpected context: %v", m.ContextWindow)
	}
	if m.MaxOutputTokens == nil || *m.MaxOutputTokens != 262144 {
		t.Fatalf("unexpected max output: %v", m.MaxOutputTokens)
	}
}

func TestClassifyMeter(t *testing.T) {
	cases := map[string]string{
		"serverless_inference_prompt_tokens":        "input",
		"serverless_inference_cached_prompt_tokens": "cache_read",
		"serverless_inference_completion_tokens":    "output",
		"cache_creation_input_tokens":               "cache_write",
		"serverless_image_inference":                "",
		"serverless_video_inference_tokens":         "",
	}
	for meter, want := range cases {
		if got := classifyMeter(meter); got != want {
			t.Errorf("classifyMeter(%q) = %q, want %q", meter, got, want)
		}
	}
}

func TestAPIBase(t *testing.T) {
	cases := []struct {
		in, want string
	}{
		{"https://api.lyceum.ai/v1/models", "https://api.lyceum.ai/v1"},
		{"https://api.requesty.ai/v1/models/", "https://api.requesty.ai/v1"},
		{"https://api.example.com/models", "https://api.example.com"},
		{"https://api.example.com", "https://api.example.com"},
	}
	for _, c := range cases {
		if got := APIBase(c.in); got != c.want {
			t.Errorf("APIBase(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestListBareArray(t *testing.T) {
	list, err := extractModelList([]byte(`[{"id":"a"},{"id":"b"}]`))
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 {
		t.Fatalf("expected 2, got %d", len(list))
	}
}

func TestPickFloatNil(t *testing.T) {
	if _, ok := pickFloat(map[string]interface{}{}, [][]string{{"nope"}}); ok {
		t.Fatal("expected not ok")
	}
}
