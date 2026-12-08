package cmd

import (
	"fmt"
	"os"

	"github.com/MiGoller/litellm-mux/internal/client"
	"github.com/spf13/cobra"
)

var (
	flagMaxTokens      int
	flagMaxInputTokens int
	flagTpm            int
	flagRpm            int
)

var configCmd = &cobra.Command{
	Use:   "config [models...]",
	Short: "Configure model parameters (e.g. max_tokens, max_input_tokens)",
	Run: func(cmd *cobra.Command, args []string) {
		cfg := GetConfig()
		apiClient := client.NewClient(cfg.LiteLLMURL, cfg.MasterKey)
		resp := fetchModels(apiClient)
		selected := selectModels(resp, args)

		if len(selected) == 0 {
			fmt.Println("No models selected.")
			return
		}

		for _, m := range selected {
			modelID, _ := m.ModelInfo["id"].(string)
			if modelID == "" {
				modelID, _ = m.ModelInfo["model_id"].(string)
			}
			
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
			miCopy["id"] = modelID

			if flagMaxTokens > 0 {
				lpCopy["max_tokens"] = flagMaxTokens
				miCopy["max_tokens"] = flagMaxTokens
				miCopy["max_output_tokens"] = flagMaxTokens
			}
			if flagMaxInputTokens > 0 {
				miCopy["max_input_tokens"] = flagMaxInputTokens
			}
			if flagTpm > 0 {
				lpCopy["tpm"] = flagTpm
			}
			if flagRpm > 0 {
				lpCopy["rpm"] = flagRpm
			}

			payload := map[string]interface{}{
				"model_info":     miCopy,
				"litellm_params": lpCopy,
			}

			if err := apiClient.Request("POST", "/model/update", payload, nil); err != nil {
				fmt.Fprintf(os.Stderr, "Error updating model %s: %v\n", m.ModelName, err)
			} else {
				fmt.Printf("Successfully updated %s\n", m.ModelName)
			}
		}
	},
}

func init() {
	configCmd.Flags().IntVar(&flagMaxTokens, "max-tokens", 0, "Set max_tokens for the selected models")
	configCmd.Flags().IntVar(&flagMaxInputTokens, "max-input-tokens", 0, "Set max_input_tokens for the selected models")
	configCmd.Flags().IntVar(&flagTpm, "tpm", 0, "Set tpm (tokens per minute) for the selected models")
	configCmd.Flags().IntVar(&flagRpm, "rpm", 0, "Set rpm (requests per minute) for the selected models")
	modelsCmd.AddCommand(configCmd)
}
