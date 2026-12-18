package providerconfig

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadEnvExpansionAndLiteralKeyFallback(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "providers.yaml")
	content := `
providers:
  - name: a
    api_key: ${TEST_LITELLM_MUX_KEY}
    models_url: https://a.example/v1/models
    prefix: a
    provider: openai
  - name: b
    api_key_env: literal-secret-key
    models_url: https://b.example/v1/models
    provider: b
    price_unit: 1m
`
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TEST_LITELLM_MUX_KEY", "expanded-key")

	providers, _, err := Load(path)
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	if len(providers) != 2 {
		t.Fatalf("expected 2 providers, got %d", len(providers))
	}

	a := providers[0]
	if a.APIKey != "expanded-key" {
		t.Fatalf("expected expanded env key, got %q", a.APIKey)
	}
	if a.Currency != "USD" {
		t.Fatalf("expected default currency USD, got %q", a.Currency)
	}
	if a.PriceUnit != "token" {
		t.Fatalf("expected default price_unit token, got %q", a.PriceUnit)
	}
	if a.Prefix != "a" || a.Provider != "openai" {
		t.Fatalf("unexpected selector fields: prefix=%q provider=%q", a.Prefix, a.Provider)
	}

	b := providers[1]
	if b.APIKey != "literal-secret-key" {
		t.Fatalf("expected literal key fallback, got %q", b.APIKey)
	}
	if b.PriceUnit != "1m" {
		t.Fatalf("expected price_unit 1m, got %q", b.PriceUnit)
	}
}
