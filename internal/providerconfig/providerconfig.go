package providerconfig

import (
	"fmt"
	"os"
	"strings"

	"go.yaml.in/yaml/v3"
)

// ProviderConfig describes a single OpenAI-compatible provider whose prices
// and context info should be synced into LiteLLM.
type ProviderConfig struct {
	Name            string `yaml:"name"`
	APIKey          string `yaml:"api_key"`
	APIKeyEnv       string `yaml:"api_key_env"`
	ModelsURL       string `yaml:"models_url"`
	Prefix          string `yaml:"prefix"`
	Provider        string `yaml:"provider"`
	APIBase         string `yaml:"api_base"`
	Currency        string `yaml:"currency"`
	PriceUnit       string `yaml:"price_unit"`
	InputField      string `yaml:"input_field"`
	OutputField     string `yaml:"output_field"`
	CacheReadField  string `yaml:"cache_read_field"`
	CacheWriteField string `yaml:"cache_write_field"`
	ContextField    string `yaml:"context_field"`
}

// WebhookConfig describes the webhook configuration for update notifications.
type WebhookConfig struct {
	URL            string            `yaml:"url"`
	Secret         string            `yaml:"secret"`
	Headers        map[string]string `yaml:"headers"`
	Retry          WebhookRetry      `yaml:"retry"`
	TimeoutSeconds int               `yaml:"timeout_seconds"`
}

// WebhookRetry describes retry behavior for webhook delivery.
type WebhookRetry struct {
	MaxAttempts     int `yaml:"max_attempts"`
	BackoffSeconds  int `yaml:"backoff_seconds"`
}

// Config is the top-level structure of the providers configuration file.
type Config struct {
	Providers []ProviderConfig `yaml:"providers"`
	Webhook   *WebhookConfig   `yaml:"webhook"`
}

// Load reads a YAML configuration file, expands environment variable
// references (${VAR}) in all string fields, and returns the provider list and webhook config.
func Load(path string) ([]ProviderConfig, *WebhookConfig, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, nil, fmt.Errorf("failed to read config %s: %w", path, err)
	}

	var cfg Config
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		return nil, nil, fmt.Errorf("failed to parse config %s: %w", path, err)
	}

	for i := range cfg.Providers {
		p := &cfg.Providers[i]
		p.APIKey = expandEnv(p.APIKey)
		p.ModelsURL = expandEnv(p.ModelsURL)
		p.Prefix = expandEnv(p.Prefix)
		p.Provider = expandEnv(p.Provider)
		p.APIBase = expandEnv(p.APIBase)
		p.Currency = expandEnv(p.Currency)
		p.PriceUnit = expandEnv(p.PriceUnit)
		p.InputField = expandEnv(p.InputField)
		p.OutputField = expandEnv(p.OutputField)
		p.CacheReadField = expandEnv(p.CacheReadField)
		p.CacheWriteField = expandEnv(p.CacheWriteField)
		p.ContextField = expandEnv(p.ContextField)

		if p.APIKey == "" && p.APIKeyEnv != "" {
			if envVal := os.Getenv(p.APIKeyEnv); envVal != "" {
				p.APIKey = envVal
			} else {
				// Treat the api_key_env value itself as the literal key so users
				// can put the key directly under api_key_env as well.
				p.APIKey = p.APIKeyEnv
			}
		}
		if p.Currency == "" {
			p.Currency = "USD"
		}
		if p.PriceUnit == "" {
			p.PriceUnit = "token"
		}
	}

	if cfg.Webhook != nil {
		cfg.Webhook.URL = expandEnv(cfg.Webhook.URL)
		cfg.Webhook.Secret = expandEnv(cfg.Webhook.Secret)
		for k, v := range cfg.Webhook.Headers {
			cfg.Webhook.Headers[k] = expandEnv(v)
		}
		if cfg.Webhook.Retry.MaxAttempts == 0 {
			cfg.Webhook.Retry.MaxAttempts = 3
		}
		if cfg.Webhook.Retry.BackoffSeconds == 0 {
			cfg.Webhook.Retry.BackoffSeconds = 5
		}
		if cfg.Webhook.TimeoutSeconds == 0 {
			cfg.Webhook.TimeoutSeconds = 10
		}
	}

	return cfg.Providers, cfg.Webhook, nil
}

func expandEnv(s string) string {
	return os.Expand(s, func(key string) string {
		if v, ok := os.LookupEnv(key); ok {
			return v
		}
		return "${" + key + "}"
	})
}

// HasUnresolvedEnv returns true if any string field still contains an
// unreplaced ${VAR} placeholder.
func (p *ProviderConfig) HasUnresolvedEnv() bool {
	fields := []string{
		p.APIKey, p.ModelsURL, p.Prefix, p.Provider, p.APIBase,
		p.Currency, p.PriceUnit, p.InputField, p.OutputField,
		p.CacheReadField, p.CacheWriteField, p.ContextField,
	}
	for _, f := range fields {
		if strings.Contains(f, "${") {
			return true
		}
	}
	return false
}
