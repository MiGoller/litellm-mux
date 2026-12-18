package cmd

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/MiGoller/litellm-mux/internal/client"
	"github.com/MiGoller/litellm-mux/internal/models"
	"github.com/MiGoller/litellm-mux/internal/output"
	"github.com/MiGoller/litellm-mux/internal/providerconfig"
	"github.com/MiGoller/litellm-mux/internal/webhook"
	"github.com/spf13/cobra"
)

var (
	flagCheckJSON           bool
	flagCheckOnline         bool
	flagCheckVerbose        bool
	flagCheckTimeout        int
	flagTagOnFailure        bool
	flagTagName             string
	flagTagNameNotFound     string
	flagBlockOn             string
	flagNoBlock             bool
	flagCheckOutput         string
	flagCheckWebhookURL     string
)

type checkResult struct {
	ModelName  string `json:"model_name"`
	ModelID    string `json:"model_id"`
	Provider   string `json:"provider"`
	Credential string `json:"credential"`
	Reachable  bool   `json:"reachable"`
	Disabled   bool   `json:"disabled"`
	DurationMs int64  `json:"duration_ms,omitempty"`
	Action     string `json:"action,omitempty"`
	Reason     string `json:"reason,omitempty"`
}

var checkCmd = &cobra.Command{
	Use:   "check [models...]",
	Short: "Check if models are reachable/configured on the LiteLLM proxy",
	Long: `Check whether configured models are present on the LiteLLM proxy and not disabled/blocked.

Model selection works like other models subcommands:
  - Positional args select models by exact name or ID
  - The persistent -f filter (set on the models group) selects models by column (e.g. -f 'provider:openai')

By default only the configuration state is checked (present + not disabled).
With --online a minimal completion request is sent to each non-disabled model
to verify it is actually reachable end-to-end.

With --tag-on-failure, models that fail the online check are tagged on the
LiteLLM proxy. Models that time out are only tagged; models that no longer
exist (HTTP 404) are tagged and disabled.

With --block-on, specify which error reasons should trigger blocking
(comma-separated: not_found,timeout,unauthorized,server_error,blocked).
Default is "not_found". Use empty string to never block.

Examples:
  litellm-mux models check
  litellm-mux models check gpt-4o claude-3
  litellm-mux models -f "provider:deepinfra" models check
  litellm-mux models --online
  litellm-mux models check --json --online
  litellm-mux models --online --tag-on-failure --tag-name unreachable --tag-name-not-found "not found"
  litellm-mux models --online --tag-on-failure --block-on "not_found,timeout"`,
	Run: func(cmd *cobra.Command, args []string) {
		cfg := GetConfig()
		apiClient := client.NewClient(cfg.LiteLLMURL, cfg.MasterKey)

		resp := fetchModels(apiClient)

		// Without args or -f filters, check all models on the server.
		var selected []models.ModelData
		if len(args) == 0 && len(flagModelsFilters) == 0 {
			selected = resp.Data
		} else {
			selected = selectModels(resp, args)
		}
		if len(selected) == 0 {
			if flagCheckJSON {
				fmt.Println("[]")
			} else {
				fmt.Println("No models to check.")
			}
			return
		}

		var results []checkResult
		allReachable := true

		for _, m := range selected {
			modelID, _ := m.ModelInfo["id"].(string)
			if modelID == "" {
				modelID, _ = m.ModelInfo["model_id"].(string)
			}
			mName := m.ModelName
			if mName == "" {
				if mn, ok := m.ModelInfo["model_name"].(string); ok {
					mName = mn
				} else {
					mName = "N/A"
				}
			}

			provider, _ := m.LitellmParams["custom_llm_provider"].(string)
			if provider == "" {
				provider, _ = m.LitellmParams["model"].(string)
			}
			if provider == "" {
				provider = "N/A"
			}

			credential := credentialName(m)

			disabled := false
			for _, mp := range []map[string]interface{}{m.ModelInfo, m.LitellmParams} {
				for _, key := range []string{"disabled", "blocked"} {
					if dl, ok := mp[key]; ok {
						val := false
						switch v := dl.(type) {
						case bool:
							val = v
						case string:
							val = (v == "true" || v == "1")
						case float64:
							val = (v == 1)
						}
						if val {
							disabled = true
							break
						}
					}
				}
				if disabled {
					break
				}
			}

			reachable := true
			var reason string
			if disabled {
				reachable = false
				reason = "model is disabled/blocked"
				allReachable = false
			} else if flagCheckOnline {
				if flagCheckVerbose && !flagCheckJSON {
					fmt.Printf(" %s Checking online: %s (%s) ...\n", colorCyan("🔍"), mName, modelID)
				}
				start := time.Now()
				ok, err, action, reason := checkModelOnline(apiClient, m)
				durationMs := time.Since(start).Milliseconds()
				if err != nil {
					reachable = false
					allReachable = false
					if flagTagOnFailure && action != "" {
						tagToUse := flagTagName
						if action == "tag_and_disable" {
							tagToUse = flagTagNameNotFound
						}
						if err := applyRemediation(apiClient, m, action, tagToUse); err != nil {
							fmt.Fprintf(os.Stderr, "Error tagging %s: %v\n", mName, err)
						}
					}
				} else if !ok {
					reachable = false
					reason = "online check returned non-2xx"
					allReachable = false
					if flagTagOnFailure && action != "" {
						tagToUse := flagTagName
						if action == "tag_and_disable" {
							tagToUse = flagTagNameNotFound
						}
						if err := applyRemediation(apiClient, m, action, tagToUse); err != nil {
							fmt.Fprintf(os.Stderr, "Error tagging %s: %v\n", mName, err)
						}
					}
				}
				results = append(results, checkResult{
					ModelName:  mName,
					ModelID:    modelID,
					Provider:   provider,
					Credential: credential,
					Reachable:  reachable,
					Disabled:   disabled,
					DurationMs: durationMs,
					Action:     action,
					Reason:     reason,
				})
				continue
			}

			results = append(results, checkResult{
				ModelName:  mName,
				ModelID:    modelID,
				Provider:   provider,
				Credential: credential,
				Reachable:  reachable,
				Disabled:   disabled,
				Reason:     reason,
			})
		}

		// Determine output format (--json is deprecated, use --output json)
		outputFormat := flagCheckOutput
		if flagCheckJSON {
			outputFormat = "json"
		}

		formatter := output.NewFormatter(output.OutputFormat(outputFormat), rootCmd.Version)
		
		mode := "configured"
		if flagCheckOnline {
			mode = "online"
		}
		
		// Convert checkResult to output format
		checkResults := make([]output.CheckResult, len(results))
		for i, r := range results {
			checkResults[i] = output.CheckResult{
				ModelName:  r.ModelName,
				ModelID:    r.ModelID,
				Provider:   r.Provider,
				Credential: r.Credential,
				Reachable:  r.Reachable,
				Disabled:   r.Disabled,
				DurationMs: r.DurationMs,
				Action:     r.Action,
				Reason:     r.Reason,
			}
		}
		
		checkOutput := output.CheckOutput{
			Version:   rootCmd.Version,
			Timestamp: time.Now().UTC().Format(time.RFC3339),
			Mode:      mode,
			Summary: output.CheckSummary{
				Total:       len(results),
				Reachable:   countReachable(results),
				Unreachable: countUnreachable(results),
			},
			Results: checkResults,
		}

		outputStr, err := formatter.FormatCheckOutput(&checkOutput)
		if err != nil {
			fmt.Fprintf(os.Stderr, "Error formatting output: %v\n", err)
			os.Exit(1)
		}

		if outputFormat == "json" {
			fmt.Println(outputStr)
		} else {
			// For text output, use the existing pretty format
			fmt.Printf(" %s Checked %d model(s) on %s (%s):\n", colorCyan("📋"), len(results), cfg.LiteLLMURL, mode)
			fmt.Println(strings.Repeat("-", 86))

			for _, r := range results {
				icon, statusColor := statusIconAndColor(r)
				status := "OK"
				if !r.Reachable {
					status = "UNREACHABLE"
				}
				durationStr := "-"
				if flagCheckOnline && r.DurationMs > 0 {
					durationStr = fmt.Sprintf("%dms", r.DurationMs)
				}
				actionStr := "-"
				if r.Action != "" {
					actionStr = r.Action
				}
				shortReason := reasonSummary(r.Reason)
				fmt.Printf("  %s %-26s | %-14s | %-16s | %-10s | %-8s | %-12s | %s\n",
					icon, r.ModelName, r.Provider, r.Credential, color(status, statusColor), durationStr, actionStr, shortReason)
			}
			fmt.Println(strings.Repeat("-", 86))

			if !allReachable {
				fmt.Printf(" %s Warning: %d model(s) are not reachable.\n", colorRed("⚠️"), countUnreachable(results))
				os.Exit(1)
			}
			fmt.Printf(" %s All models are reachable.\n", colorGreen("✅"))
		}

		// Send webhook if URL provided
		if flagCheckWebhookURL != "" {
			webhookConfig := &providerconfig.WebhookConfig{
				URL: flagCheckWebhookURL,
			}
			sender := webhook.NewSender(webhookConfig)
			if sender != nil {
				payload, _ := json.Marshal(checkOutput)
				if err := sender.Send(payload); err != nil {
					fmt.Fprintf(os.Stderr, "Webhook delivery failed: %v\n", err)
				}
			}
		}
	},
}

func credentialName(m models.ModelData) string {
	if c, ok := m.ModelInfo["litellm_credential_name"].(string); ok && c != "" {
		return c
	}
	if c, ok := m.LitellmParams["litellm_credential_name"].(string); ok && c != "" {
		return c
	}
	return "-"
}

func statusIconAndColor(r checkResult) (string, string) {
	if r.Disabled || !r.Reachable {
		return colorRed("❌"), "red"
	}
	return colorGreen("✅"), "green"
}

func checkModelOnline(apiClient *client.Client, m models.ModelData) (bool, error, string, string) {
	modelName := m.ModelName
	if modelName == "" {
		if mn, ok := m.ModelInfo["model_name"].(string); ok {
			modelName = mn
		} else {
			return false, fmt.Errorf("no model name available"), "", ""
		}
	}

	// Separate client with a short timeout for the online check.
	onlineClient := *apiClient
	onlineClient.HTTPClient = &http.Client{Timeout: time.Duration(flagCheckTimeout) * time.Second}

	endpoint := "/chat/completions"
	payload := map[string]interface{}{
		"model": modelName,
		"messages": []map[string]string{
			{"role": "user", "content": "Hi"},
		},
		"max_tokens": 1,
	}

	if modelMode(m) == "embedding" {
		endpoint = "/embeddings"
		payload = map[string]interface{}{
			"model": modelName,
			"input":  "Hi",
		}
	}

	var result map[string]interface{}
	err := onlineClient.Request("POST", endpoint, payload, &result)
	if err != nil {
		errStr := err.Error()
		reason := reasonFromError(errStr)
		shouldBlock := shouldBlockOnReason(reason)
		action := "tag"
		if shouldBlock {
			action = "tag_and_disable"
		}
		return false, err, action, reason
	}
	return true, nil, "", ""
}

// modelMode returns the deployment mode of a model (e.g. "chat", "embedding").
func modelMode(m models.ModelData) string {
	for _, mp := range []map[string]interface{}{m.LitellmParams, m.ModelInfo} {
		if mode, ok := mp["mode"].(string); ok && mode != "" {
			return strings.ToLower(mode)
		}
	}
	return "chat"
}

// reasonFromError extracts a short reason string from the error message.
func reasonFromError(errStr string) string {
	lower := strings.ToLower(errStr)
	if strings.Contains(lower, "context deadline exceeded") || strings.Contains(lower, "client.timeout exceeded") {
		return "timeout"
	}
	if strings.Contains(lower, "status 404") || strings.Contains(lower, "404") || strings.Contains(lower, "notfounderror") || strings.Contains(lower, "no longer available") {
		return "not_found"
	}
	if strings.Contains(lower, "status 401") || strings.Contains(lower, "unauthorized") {
		return "unauthorized"
	}
	if strings.Contains(lower, "status 5") {
		return "server_error"
	}
	if strings.Contains(lower, "permission denied") || strings.Contains(lower, "model is blocked") {
		return "blocked"
	}
	return "unknown"
}

// shouldBlockOnReason returns true if the given reason should trigger blocking based on the --block-on flag.
func shouldBlockOnReason(reason string) bool {
	if flagNoBlock {
		return false
	}
	if flagBlockOn == "" {
		// Default: block on not_found (preserves backward compatibility)
		return reason == "not_found"
	}
	for _, r := range strings.Split(flagBlockOn, ",") {
		if strings.TrimSpace(r) == reason {
			return true
		}
	}
	return false
}

func applyRemediation(apiClient *client.Client, m models.ModelData, action, tagName string) error {
	modelID, _ := m.ModelInfo["id"].(string)
	if modelID == "" {
		modelID, _ = m.ModelInfo["model_id"].(string)
	}
	if modelID == "" || modelID == "-" {
		return fmt.Errorf("no model ID available for remediation")
	}

	// First, update tags via /model/update (tags work correctly there)
	lpCopy := make(map[string]interface{})
	for k, v := range m.LitellmParams {
		lpCopy[k] = v
	}
	existingTags := lpCopy["tags"]
	var tags []string
	if existingTags != nil {
		switch t := existingTags.(type) {
		case []interface{}:
			for _, item := range t {
				tags = append(tags, fmt.Sprintf("%v", item))
			}
		case []string:
			tags = append(tags, t...)
		case string:
			tags = append(tags, t)
		}
	}
	found := false
	for _, t := range tags {
		if t == tagName {
			found = true
			break
		}
	}
	if !found {
		tags = append(tags, tagName)
	}
	lpCopy["tags"] = tags

	// Then block/unblock using dedicated endpoints
	if action == "tag_and_disable" {
		if err := apiClient.BlockModel(modelID); err != nil {
			return fmt.Errorf("block model failed: %w", err)
		}
	}

	// Always update tags via /model/update
	miCopy := make(map[string]interface{})
	for k, v := range m.ModelInfo {
		if k != "id" && k != "db_model" && k != "key" {
			miCopy[k] = v
		}
	}
	miCopy["id"] = modelID

	payload := map[string]interface{}{
		"model_info":     miCopy,
		"litellm_params": lpCopy,
	}

	return apiClient.Request("POST", "/model/update", payload, nil)
}

func countUnreachable(results []checkResult) int {
	n := 0
	for _, r := range results {
		if !r.Reachable {
			n++
		}
	}
	return n
}

func countReachable(results []checkResult) int {
	n := 0
	for _, r := range results {
		if r.Reachable {
			n++
		}
	}
	return n
}

func reasonSummary(reason string) string {
	lower := strings.ToLower(reason)
	if strings.Contains(lower, "context deadline exceeded") || strings.Contains(lower, "client.timeout exceeded") {
		return "timed out"
	}
	if strings.Contains(lower, "status 404") || strings.Contains(lower, "404") || strings.Contains(lower, "notfounderror") || strings.Contains(lower, "no longer available") {
		return "not found"
	}
	if strings.Contains(lower, "status 401") || strings.Contains(lower, "unauthorized") {
		return "unauthorized"
	}
	if strings.Contains(lower, "status 5") {
		return "server error"
	}
	if reason == "online check returned non-2xx" {
		return "non-2xx response"
	}
	if reason != "" {
		return reason
	}
	return "-"
}

func color(s, c string) string {
	codes := map[string]string{
		"red":    "\033[31m",
		"green":  "\033[32m",
		"yellow": "\033[33m",
		"blue":   "\033[34m",
		"cyan":   "\033[36m",
		"reset":  "\033[0m",
	}
	code, ok := codes[c]
	if !ok {
		return s
	}
	return code + s + codes["reset"]
}

func colorRed(s string) string   { return color(s, "red") }
func colorGreen(s string) string { return color(s, "green") }
func colorCyan(s string) string  { return color(s, "cyan") }

func init() {
	checkCmd.Flags().BoolVar(&flagCheckJSON, "json", false, "Output results as JSON (deprecated, use --output json)")
	checkCmd.Flags().BoolVar(&flagCheckOnline, "online", false, "Send a minimal completion request to each non-disabled model to verify end-to-end reachability")
	checkCmd.Flags().BoolVarP(&flagCheckVerbose, "verbose", "v", false, "Verbose output: show which model is currently being checked online")
	checkCmd.Flags().IntVar(&flagCheckTimeout, "timeout", 15, "Timeout in seconds for the online check (only used with --online)")
	checkCmd.Flags().BoolVar(&flagTagOnFailure, "tag-on-failure", false, "Tag models that fail the online check (only used with --online)")
	checkCmd.Flags().StringVar(&flagTagName, "tag-name", "unreachable", "Tag name to apply to unreachable/timeout models (only used with --tag-on-failure)")
	checkCmd.Flags().StringVar(&flagTagNameNotFound, "tag-name-not-found", "not found", "Tag name to apply to models that no longer exist (only used with --tag-on-failure)")
	checkCmd.Flags().StringVar(&flagBlockOn, "block-on", "not_found", "Comma-separated list of error reasons that should trigger blocking (e.g. not_found,timeout,unauthorized,server_error).")
	checkCmd.Flags().BoolVar(&flagNoBlock, "no-block", false, "Never block models, only tag them (overrides --block-on)")
	checkCmd.Flags().StringVar(&flagCheckOutput, "output", "text", "Output format: text (default) or json")
	checkCmd.Flags().StringVar(&flagCheckWebhookURL, "webhook-url", "", "Webhook URL to send check results")
// modelsCmd.AddCommand(checkCmd) // Removed duplicate registration
}