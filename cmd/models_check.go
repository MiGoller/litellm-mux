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
	"github.com/spf13/cobra"
)

var (
	flagCheckJSON       bool
	flagCheckOnline     bool
	flagCheckVerbose    bool
	flagCheckTimeout    int
	flagTagOnFailure    bool
	flagTagName         string
	flagTagNameNotFound string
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

Examples:
  litellm-mux models check
  litellm-mux models check gpt-4o claude-3
  litellm-mux models -f "provider:deepinfra" models check
  litellm-mux models --online
  litellm-mux models check --json --online
  litellm-mux models --online --tag-on-failure --tag-name unreachable --tag-name-not-found "not found"`,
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
			var action string
			if disabled {
				reachable = false
				reason = "model is disabled/blocked"
				allReachable = false
			} else if flagCheckOnline {
				if flagCheckVerbose && !flagCheckJSON {
					fmt.Printf(" %s Checking online: %s (%s) ...\n", colorCyan("🔍"), mName, modelID)
				}
				start := time.Now()
				ok, err, act := checkModelOnline(apiClient, m)
				durationMs := time.Since(start).Milliseconds()
				action = act
				if err != nil {
					reachable = false
					reason = err.Error()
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

		if flagCheckJSON {
			out, err := json.MarshalIndent(results, "", "  ")
			if err != nil {
				fmt.Fprintf(os.Stderr, "Error marshaling JSON: %v\n", err)
				os.Exit(1)
			}
			fmt.Println(string(out))
			return
		}

		mode := "configured"
		if flagCheckOnline {
			mode = "online"
		}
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

func checkModelOnline(apiClient *client.Client, m models.ModelData) (bool, error, string) {
	modelName := m.ModelName
	if modelName == "" {
		if mn, ok := m.ModelInfo["model_name"].(string); ok {
			modelName = mn
		} else {
			return false, fmt.Errorf("no model name available"), ""
		}
	}

	// Separate client with a short timeout for the online check.
	onlineClient := *apiClient
	onlineClient.HTTPClient = &http.Client{Timeout: time.Duration(flagCheckTimeout) * time.Second}

	payload := map[string]interface{}{
		"model": modelName,
		"messages": []map[string]string{
			{"role": "user", "content": "Hi"},
		},
		"max_tokens": 1,
	}

	var result map[string]interface{}
	err := onlineClient.Request("POST", "/chat/completions", payload, &result)
	if err != nil {
		errStr := err.Error()
		if strings.Contains(errStr, "context deadline exceeded") || strings.Contains(errStr, "Client.Timeout exceeded") {
			return false, err, "tag"
		}
		if strings.Contains(errStr, "status 404") || strings.Contains(errStr, "404") {
			return false, err, "tag_and_disable"
		}
		return false, err, "tag"
	}
	return true, nil, ""
}

func applyRemediation(apiClient *client.Client, m models.ModelData, action, tagName string) error {
	modelID, _ := m.ModelInfo["id"].(string)
	if modelID == "" {
		modelID, _ = m.ModelInfo["model_id"].(string)
	}
	if modelID == "" || modelID == "-" {
		return fmt.Errorf("no model ID available for remediation")
	}

	// Copy existing litellm_params and model_info
	lpCopy := make(map[string]interface{})
	for k, v := range m.LitellmParams {
		lpCopy[k] = v
	}
	miCopy := make(map[string]interface{})
	for k, v := range m.ModelInfo {
		if k != "id" && k != "db_model" && k != "key" {
			miCopy[k] = v
		}
	}

	// Add tag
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
	// Avoid duplicate tag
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

	if action == "tag_and_disable" {
		lpCopy["blocked"] = true
		miCopy["blocked"] = true
	}
	miCopy["id"] = modelID

	payload := map[string]interface{}{
		"model_info":     miCopy,
		"litellm_params": lpCopy,
	}

	var result map[string]interface{}
	return apiClient.Request("POST", "/model/update", payload, &result)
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
	checkCmd.Flags().BoolVar(&flagCheckJSON, "json", false, "Output results as JSON")
	checkCmd.Flags().BoolVar(&flagCheckOnline, "online", false, "Send a minimal completion request to each non-disabled model to verify end-to-end reachability")
	checkCmd.Flags().BoolVarP(&flagCheckVerbose, "verbose", "v", false, "Verbose output: show which model is currently being checked online")
	checkCmd.Flags().IntVar(&flagCheckTimeout, "timeout", 15, "Timeout in seconds for the online check (only used with --online)")
	checkCmd.Flags().BoolVar(&flagTagOnFailure, "tag-on-failure", false, "Tag models that fail the online check (only used with --online)")
	checkCmd.Flags().StringVar(&flagTagName, "tag-name", "unreachable", "Tag name to apply to unreachable models (only used with --tag-on-failure)")
	checkCmd.Flags().StringVar(&flagTagNameNotFound, "tag-name-not-found", "not found", "Tag name to apply to models that no longer exist (only used with --tag-on-failure)")
	modelsCmd.AddCommand(checkCmd)
}
