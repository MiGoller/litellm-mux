package client

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"
)

type Client struct {
	BaseURL    string
	MasterKey  string
	HTTPClient *http.Client
}

func NewClient(baseURL, masterKey string) *Client {
	return &Client{
		BaseURL:   baseURL,
		MasterKey: masterKey,
		HTTPClient: &http.Client{
			Timeout: 30 * time.Second,
		},
	}
}

func (c *Client) Request(method, endpoint string, body interface{}, result interface{}) error {
	url := c.BaseURL + endpoint

	var bodyReader io.Reader
	if body != nil {
		jsonBody, err := json.Marshal(body)
		if err != nil {
			return fmt.Errorf("failed to marshal request body: %w", err)
		}
		bodyReader = bytes.NewReader(jsonBody)
	}

	req, err := http.NewRequest(method, url, bodyReader)
	if err != nil {
		return fmt.Errorf("failed to create request: %w", err)
	}

	req.Header.Set("Authorization", "Bearer "+c.MasterKey)
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.HTTPClient.Do(req)
	if err != nil {
		return fmt.Errorf("request failed: %w", err)
	}
	defer resp.Body.Close()

	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return fmt.Errorf("failed to read response body: %w", err)
	}

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("API error (status %d): %s", resp.StatusCode, string(respBody))
	}

	if result != nil && len(respBody) > 0 {
		if err := json.Unmarshal(respBody, result); err != nil {
			return fmt.Errorf("failed to unmarshal response: %w (body: %s)", err, string(respBody))
		}
	}

	return nil
}

func (c *Client) BlockModel(modelID string) error {
	var result map[string]interface{}
	return c.Request("POST", "/model/block", map[string]string{"model_id": modelID}, &result)
}

func (c *Client) UnblockModel(modelID string) error {
	var result map[string]interface{}
	return c.Request("POST", "/model/unblock", map[string]string{"model_id": modelID}, &result)
}
