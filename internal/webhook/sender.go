package webhook

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"time"

	"github.com/MiGoller/litellm-mux/internal/providerconfig"
)

// Sender handles webhook delivery with retry logic and HMAC signing.
type Sender struct {
	config *providerconfig.WebhookConfig
	client *http.Client
}

// NewSender creates a new webhook sender.
func NewSender(config *providerconfig.WebhookConfig) *Sender {
	if config == nil {
		return nil
	}
	timeout := time.Duration(config.TimeoutSeconds) * time.Second
	if timeout == 0 {
		timeout = 10 * time.Second
	}
	return &Sender{
		config: config,
		client: &http.Client{Timeout: timeout},
	}
}

// Send sends the payload to the webhook URL with retries and HMAC signing.
func (s *Sender) Send(payload []byte) error {
	if s == nil || s.config == nil || s.config.URL == "" {
		return nil // No webhook configured
	}

	maxAttempts := s.config.Retry.MaxAttempts
	if maxAttempts == 0 {
		maxAttempts = 3
	}
	backoff := time.Duration(s.config.Retry.BackoffSeconds) * time.Second
	if backoff == 0 {
		backoff = 5 * time.Second
	}

	var lastErr error
	for attempt := 1; attempt <= maxAttempts; attempt++ {
		err := s.sendOnce(payload)
		if err == nil {
			return nil
		}
		lastErr = err
		if attempt < maxAttempts {
			time.Sleep(backoff * time.Duration(attempt)) // Exponential backoff
		}
	}
	return fmt.Errorf("webhook delivery failed after %d attempts: %w", maxAttempts, lastErr)
}

// sendOnce sends the payload once.
func (s *Sender) sendOnce(payload []byte) error {
	req, err := http.NewRequest("POST", s.config.URL, bytes.NewReader(payload))
	if err != nil {
		return fmt.Errorf("failed to create request: %w", err)
	}

	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "litellm-mux-webhook")
	req.Header.Set("X-Litellm-Mux-Version", "0.4.0") // TODO: pass version dynamically

	// Add custom headers
	for k, v := range s.config.Headers {
		req.Header.Set(k, v)
	}

	// Add HMAC signature if secret is configured
	if s.config.Secret != "" {
		signature := s.signPayload(payload)
		req.Header.Set("X-Signature", signature)
	}

	resp, err := s.client.Do(req)
	if err != nil {
		return fmt.Errorf("request failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("webhook returned status %d", resp.StatusCode)
	}

	return nil
}

// signPayload creates an HMAC-SHA256 signature of the payload.
func (s *Sender) signPayload(payload []byte) string {
	mac := hmac.New(sha256.New, []byte(s.config.Secret))
	mac.Write(payload)
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}