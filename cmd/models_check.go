package cmd

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"github.com/MiGoller/litellm-mux/internal/client"
	"github.com/spf13/cobra"
)

var (
	flagCheckJSON bool
)

type checkResult struct {
	ModelName  string `json:"model_name"`
	ModelID    string `json:"model_id"`
	Provider   string `json:"provider"`
	Reachable  bool   `json:"reachable"`
	Disabled   bool   `json:"disabled"`
	Reason     string `json:"reason,omitempty"`
}

var checkCmd = &cobra.Command{
	Use:   "check [models...]",
	Short: "Check if models are reachable/configured on the LiteLLM proxy",
	Long: `Check whether configured models are present on the LiteLLM proxy and not disabled/blocked.

Model selection works like other models subcommands:
  - Positional args select models by exact name or ID
  - The persistent -f filter (set on the models group) selects models by column (e.g. -f 'provider:openai')

Examples:
  litellm-mux models check
  litellm-mux models check gpt-4o claude-3
  litellm-mux models -f "provider:deepinfra" models check
  litellm-mux models check --json`,
	Run: func(cmd *cobra.Command, args []string) {
		cfg := GetConfig()
		apiClient := client.NewClient(cfg.LiteLLMURL, cfg.MasterKey)

		resp := fetchModels(apiClient)

		selected := selectModels(resp, args)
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
			}

			results = append(results, checkResult{
				ModelName: mName,
				ModelID:   modelID,
				Provider:  provider,
				Reachable: reachable,
				Disabled:  disabled,
				Reason:    reason,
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

		fmt.Printf("Checked %d model(s) on %s:\n", len(results), cfg.LiteLLMURL)
		fmt.Println(strings.Repeat("-", 70))

		for _, r := range results {
			status := "OK"
			if !r.Reachable {
				status = "UNREACHABLE"
			}
			fmt.Printf("  %-30s | %-15s | %-10s | %s\n", r.ModelName, r.Provider, status, r.Reason)
		}
		fmt.Println(strings.Repeat("-", 70))

		if !allReachable {
			fmt.Printf("Warning: %d model(s) are not reachable.\n", countUnreachable(results))
			os.Exit(1)
		}
		fmt.Println("All models are reachable.")
	},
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

func init() {
	checkCmd.Flags().BoolVar(&flagCheckJSON, "json", false, "Output results as JSON")
	modelsCmd.AddCommand(checkCmd)
}
