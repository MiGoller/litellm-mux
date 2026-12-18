package cmd

import (
	"bufio"
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/MiGoller/litellm-mux/internal/client"
	"github.com/MiGoller/litellm-mux/internal/filter"
	"github.com/MiGoller/litellm-mux/internal/models"
	"github.com/MiGoller/litellm-mux/internal/provider"
	"github.com/spf13/cobra"
)

var (
	flagUpdateProvider        string
	flagUpdatePrefix          string
	flagUpdateAPIKey          string
	flagUpdateModelsURL       string
	flagUpdateAPIBase         string
	flagUpdatePriceUnit       string // "token" or "1m"
	flagUpdateCurrency        string
	flagUpdateInputField      string
	flagUpdateOutputField     string
	flagUpdateCacheReadField  string
	flagUpdateCacheWriteField string
	flagUpdateContextField    string
	flagUpdateDryRun          bool
	flagUpdateYes             bool
)

var updateModelsCmd = &cobra.Command{
	Use:   "update",
	Short: "Sync model prices and context from a provider into LiteLLM",
	Long: `Fetch the model list from an OpenAI-compatible provider (API key +
Models-URL), extract pricing and context information, and sync it into the
matching LiteLLM models (/model/update).

For providers you had to add as OpenAI-compatible (e.g. Lyceum, Requesty,
DeepInfra, Novita), LiteLLM models usually carry a name prefix, e.g.
lyceum/deepseek/deepseek/deepseek-v4.1-flash-1214. Use --prefix to select
those models; the prefix is stripped to obtain the provider model id which is
matched against the provider's model list.

Matching is done on the provider model id:
  - with --prefix: LiteLLM model_name must start with <prefix>/ and the
    remainder is matched against the provider model id.
  - otherwise: litellm_params.model is matched against the provider model id.

Which LiteLLM models are considered is controlled by --prefix, --provider
(custom_llm_provider match), --api-base or the persistent -f filter. At least
one selector is required.

Prices are expected per token from the provider; use --price-unit 1m if the
provider lists prices per 1M tokens.

Examples:
  litellm-mux models update --prefix lyceum --provider openai \
      --api-key \$LYCEUM_KEY --models-url https://api.lyceum.ai/v1/models
  litellm-mux models -f "provider:openai" update --prefix deepinfra \
      --api-key \$DEEPINFRA_KEY --models-url https://api.deepinfra.com/v1/models --dry-run
  litellm-mux models update --prefix novita --api-key \$NOVITA_KEY \
      --models-url https://api.novita.ai/v1/models --price-unit 1m -y`,
	Run: func(cmd *cobra.Command, args []string) {
		if flagUpdateAPIKey == "" {
			fmt.Fprintln(os.Stderr, "Error: --api-key is required")
			os.Exit(1)
		}
		if flagUpdateModelsURL == "" {
			fmt.Fprintln(os.Stderr, "Error: --models-url is required")
			os.Exit(1)
		}
		if flagUpdatePrefix == "" && flagUpdateProvider == "" && len(flagModelsFilters) == 0 && len(args) == 0 {
			fmt.Fprintln(os.Stderr, "Error: provide at least one selector (--prefix, --provider, -f filter, or model names)")
			os.Exit(1)
		}

		pricePer1M := flagUpdatePriceUnit == "1m"

		cfg := GetConfig()
		apiClient := client.NewClient(cfg.LiteLLMURL, cfg.MasterKey)

		// 1. Fetch provider models
		provModels, err := provider.List(flagUpdateModelsURL, flagUpdateAPIKey, provider.Options{
			InputField:      flagUpdateInputField,
			OutputField:     flagUpdateOutputField,
			CacheReadField:  flagUpdateCacheReadField,
			CacheWriteField: flagUpdateCacheWriteField,
			ContextField:    flagUpdateContextField,
			Currency:        flagUpdateCurrency,
		})
		if err != nil {
			fmt.Fprintf(os.Stderr, "Error fetching provider models: %v\n", err)
			os.Exit(1)
		}
		if len(provModels) == 0 {
			fmt.Println("No models returned by provider.")
			return
		}

		// Index provider models by id for lookup.
		provByID := make(map[string]provider.Model, len(provModels))
		for _, m := range provModels {
			if m.ID != "" {
				provByID[m.ID] = m
			}
		}

		// 2. Fetch LiteLLM models
		resp := fetchModels(apiClient)

		// 3. Select the LiteLLM models belonging to this provider.
		selected := selectProviderModels(resp, flagUpdatePrefix, flagUpdateProvider, flagUpdateAPIBase, args)
		if len(selected) == 0 {
			fmt.Println("No matching LiteLLM models found for this provider.")
			return
		}

		// 4. Build update plans: match LiteLLM model to provider model by model id.
		type plan struct {
			ModelName string
			ModelID   string
			Payload   map[string]interface{}
			Changes   []string
			Matched   bool
			Provider  provider.Model
		}

		var plans []plan
		for _, m := range selected {
			modelID, _ := m.ModelInfo["id"].(string)
			if modelID == "" {
				modelID, _ = m.ModelInfo["model_id"].(string)
			}

			// Derive the provider model id. With --prefix the LiteLLM name is
			// <prefix>/<provider-model-id>, so strip the prefix.
			providerModelID := providerModelIDFor(m, flagUpdatePrefix)
			pm, found := provByID[providerModelID]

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

			var changes []string
			toPerToken := func(v float64) float64 {
				if pricePer1M {
					return v / 1_000_000
				}
				return v
			}

			if found {
				if pm.InputCostPerToken != nil {
					val := toPerToken(*pm.InputCostPerToken)
					miCopy["input_cost_per_token"] = val
					lpCopy["input_cost_per_token"] = val
					changes = append(changes, "INPUT: "+formatCostPer1M(val))
				}
				if pm.OutputCostPerToken != nil {
					val := toPerToken(*pm.OutputCostPerToken)
					miCopy["output_cost_per_token"] = val
					lpCopy["output_cost_per_token"] = val
					changes = append(changes, "OUTPUT: "+formatCostPer1M(val))
				}
				if pm.CacheReadCostPerToken != nil {
					val := toPerToken(*pm.CacheReadCostPerToken)
					miCopy["cache_read_input_token_cost"] = val
					lpCopy["cache_read_input_token_cost"] = val
					changes = append(changes, "CACHE READ: "+formatCostPer1M(val))
				}
				if pm.CacheWriteCostPerToken != nil {
					val := toPerToken(*pm.CacheWriteCostPerToken)
					miCopy["cache_creation_input_token_cost"] = val
					lpCopy["cache_creation_input_token_cost"] = val
					changes = append(changes, "CACHE WRITE: "+formatCostPer1M(val))
				}
				if pm.ContextWindow != nil {
					ctx := *pm.ContextWindow
					miCopy["max_input_tokens"] = ctx
					changes = append(changes, fmt.Sprintf("CONTEXT: %d tokens", ctx))
				}
				if pm.MaxOutputTokens != nil {
					mo := *pm.MaxOutputTokens
					miCopy["max_output_tokens"] = mo
					miCopy["max_tokens"] = mo
					lpCopy["max_tokens"] = mo
					changes = append(changes, fmt.Sprintf("MAX OUTPUT: %d tokens", mo))
				}
			}

			payload := map[string]interface{}{
				"model_info":     miCopy,
				"litellm_params": lpCopy,
			}
			if modelID != "" && modelID != "-" {
				miCopy["id"] = modelID
			}

			plans = append(plans, plan{
				ModelName: enableModelDisplayName(m),
				ModelID:   modelID,
				Payload:   payload,
				Changes:   changes,
				Matched:   found,
				Provider:  pm,
			})
		}

		fmt.Printf("Fetched %d provider model(s), %d LiteLLM model(s) selected for this provider.\n", len(provModels), len(selected))
		fmt.Println("Planned updates:")
		fmt.Println(strings.Repeat("-", 70))
		for _, p := range plans {
			status := "no match"
			if p.Matched {
				status = "update"
			}
			fmt.Printf("  %s (ID: %s) [%s]\n", p.ModelName, p.ModelID, status)
			for _, ch := range p.Changes {
				fmt.Printf("    - %s\n", ch)
			}
			if len(p.Changes) == 0 {
				fmt.Printf("    - (no pricing/context info available from provider)\n")
			}
			fmt.Println("    ---")
		}
		fmt.Println(strings.Repeat("-", 70))

		if flagUpdateDryRun {
			fmt.Println("[Dry-Run] Nothing was changed.")
			return
		}

		if !flagUpdateYes {
			fmt.Printf("Do you want to apply these updates? [y/N]: ")
			reader := bufio.NewReader(os.Stdin)
			input, _ := reader.ReadString('\n')
			input = strings.TrimSpace(strings.ToLower(input))
			if input != "y" && input != "yes" {
				fmt.Println("Aborted.")
				return
			}
		}

		applied := 0
		for _, p := range plans {
			if !p.Matched || len(p.Changes) == 0 {
				continue
			}
			var result map[string]interface{}
			err := apiClient.Request("POST", "/model/update", p.Payload, &result)
			if err != nil {
				fmt.Printf("Error updating %s: %v\n", p.ModelName, err)
			} else {
				applied++
				fmt.Printf("Successfully updated: %s\n", p.ModelName)
			}
		}
		fmt.Printf("Applied %d of %d update(s).\n", applied, len(plans))
	},
}

func init() {
	updateModelsCmd.Flags().StringVar(&flagUpdatePrefix, "prefix", "", "LiteLLM model name prefix, e.g. lyceum (models named lyceum/<provider-model-id>)")
	updateModelsCmd.Flags().StringVar(&flagUpdateProvider, "provider", "", "Provider name (matches custom_llm_provider, e.g. openai)")
	updateModelsCmd.Flags().StringVar(&flagUpdateAPIKey, "api-key", "", "Provider API key (required)")
	updateModelsCmd.Flags().StringVar(&flagUpdateModelsURL, "models-url", "", "Provider models endpoint URL (required)")
	updateModelsCmd.Flags().StringVar(&flagUpdateAPIBase, "api-base", "", "LiteLLM api_base to match (derived from --models-url if omitted)")
	updateModelsCmd.Flags().StringVar(&flagUpdatePriceUnit, "price-unit", "token", "Price unit from provider: token (default) or 1m")
	updateModelsCmd.Flags().StringVar(&flagUpdateCurrency, "currency", "USD", "Currency to pick when provider lists multiple currencies (e.g. USD, EUR)")
	updateModelsCmd.Flags().StringVar(&flagUpdateInputField, "input-field", "", "Override JSON field for input price")
	updateModelsCmd.Flags().StringVar(&flagUpdateOutputField, "output-field", "", "Override JSON field for output price")
	updateModelsCmd.Flags().StringVar(&flagUpdateCacheReadField, "cache-read-field", "", "Override JSON field for cache read price")
	updateModelsCmd.Flags().StringVar(&flagUpdateCacheWriteField, "cache-write-field", "", "Override JSON field for cache write price")
	updateModelsCmd.Flags().StringVar(&flagUpdateContextField, "context-field", "", "Override JSON field for context window")
	updateModelsCmd.Flags().BoolVarP(&flagUpdateDryRun, "dry-run", "n", false, "Show the plan without making changes")
	updateModelsCmd.Flags().BoolVarP(&flagUpdateYes, "yes", "y", false, "Skip confirmation prompt")

	modelsCmd.AddCommand(updateModelsCmd)
}

// formatCostPer1M renders a per-token cost as a dollar amount per 1M tokens.
func formatCostPer1M(perToken float64) string {
	s := strconv.FormatFloat(perToken*1_000_000, 'f', 4, 64)
	s = strings.TrimRight(s, "0")
	s = strings.TrimRight(s, ".")
	if s == "" || s == "-" {
		s = "0"
	}
	return "$" + s + "/1M"
}

// providerModelIDFor derives the provider model id from a LiteLLM model.
// With a prefix set, the name is <prefix>/<provider-model-id> and the prefix
// is stripped. Otherwise litellm_params.model is used.
func providerModelIDFor(m models.ModelData, prefix string) string {
	name := enableModelDisplayName(m)
	if prefix != "" {
		if strings.HasPrefix(name, prefix+"/") {
			return strings.TrimPrefix(name, prefix+"/")
		}
		return ""
	}
	if v, ok := m.LitellmParams["model"].(string); ok && v != "" {
		return v
	}
	return ""
}

// selectProviderModels returns LiteLLM models that belong to the provider.
func selectProviderModels(resp models.ModelInfoResponse, prefix, providerName, apiBase string, args []string) []models.ModelData {
	var selected []models.ModelData
	seen := make(map[string]bool)

	getID := func(m models.ModelData) string {
		id, _ := m.ModelInfo["id"].(string)
		if id == "" {
			id, _ = m.ModelInfo["model_id"].(string)
		}
		return id
	}

	add := func(m models.ModelData) {
		key := getID(m)
		if key == "" {
			key = m.ModelName
		}
		if !seen[key] {
			selected = append(selected, m)
			seen[key] = true
		}
	}

	// If positional model names/IDs are given, select those directly.
	if len(args) > 0 {
		for _, target := range args {
			found := false
			for _, m := range resp.Data {
				if target == m.ModelName || target == getID(m) {
					add(m)
					found = true
				}
			}
			if !found {
				fmt.Printf("Warning: model '%s' was not found on the server.\n", target)
			}
		}
		return selected
	}

	hasFilter := len(flagModelsFilters) > 0
	for _, m := range resp.Data {
		litellmParams := m.LitellmParams
		modelInfo := m.ModelInfo

		name := enableModelDisplayName(m)

		// Prefix match: LiteLLM model name must be <prefix>/<provider-model-id>.
		matchPrefix := true
		if prefix != "" {
			matchPrefix = strings.HasPrefix(name, prefix+"/")
		}

		// Provider match: custom_llm_provider must equal providerName.
		matchProvider := true
		if providerName != "" {
			matchProvider = false
			if p, ok := litellmParams["custom_llm_provider"].(string); ok && p == providerName {
				matchProvider = true
			} else if p, ok := modelInfo["custom_llm_provider"].(string); ok && p == providerName {
				matchProvider = true
			}
		}

		// API base match.
		matchAPIBase := true
		if apiBase != "" {
			matchAPIBase = false
			if ab, ok := litellmParams["api_base"].(string); ok && ab == apiBase {
				matchAPIBase = true
			} else if ab, ok := modelInfo["api_base"].(string); ok && ab == apiBase {
				matchAPIBase = true
			}
		}

		// Filter match (-f).
		matchFilter := true
		if hasFilter {
			matchFilter = false
			row := modelToFullRow(m)
			compiledFilters, rawFilters := filter.ParseFilters(flagModelsFilters, fullHeaders)
			if len(rawFilters) > 0 {
				for _, rf := range rawFilters {
					fmt.Fprintf(os.Stderr, "Error: invalid filter (bad regex): %s\n", rf)
				}
				os.Exit(1)
			}
			matchFilter = filter.EvaluateRow(row, compiledFilters)
		}

		if matchPrefix && matchProvider && matchAPIBase && matchFilter {
			add(m)
		}
	}

	return selected
}
