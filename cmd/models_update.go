package cmd

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/MiGoller/litellm-mux/internal/client"
	"github.com/MiGoller/litellm-mux/internal/filter"
	"github.com/MiGoller/litellm-mux/internal/models"
	"github.com/MiGoller/litellm-mux/internal/output"
	"github.com/MiGoller/litellm-mux/internal/provider"
	"github.com/MiGoller/litellm-mux/internal/providerconfig"
	"github.com/MiGoller/litellm-mux/internal/webhook"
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
	flagUpdateConfig          string
	flagUpdateForce           bool
	flagUpdateOutput          string
	flagUpdateWebhookURL      string
)

var updateModelsCmd = &cobra.Command{
	Use:   "update",
	Short: "Sync model prices and context from provider(s) into LiteLLM",
	Long: `Fetch the model list from one or more OpenAI-compatible providers,
extract pricing and context information, and sync it into the matching
LiteLLM models (/model/update).

Single provider (via flags):
  litellm-mux models update --prefix lyceum --provider openai \
      --api-key \$LYCEUM_KEY --models-url https://api.lyceum.ai/v1/models

Multiple providers (via config file):
  litellm-mux models update --config providers.yaml --dry-run

See "CONFIG FILE" below for the config file format.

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

CONFIG FILE
The --config flag points to a YAML file with a list of providers. Each entry
supports: name, api_key (or api_key_env), models_url, prefix, provider,
api_base, currency, price_unit (token|1m), input_field, output_field,
cache_read_field, cache_write_field, context_field.

Example providers.yaml:
  providers:
    - name: lyceum
      api_key_env: LYCEUM_KEY
      models_url: https://api.lyceum.ai/v1/models
      prefix: lyceum
      provider: openai
      currency: USD
      price_unit: token
    - name: deepinfra
      api_key: sk-deepinfra-...
      models_url: https://api.deepinfra.com/v1/models
      prefix: deepinfra
      provider: openai
      currency: USD
      price_unit: 1m

Examples:
  litellm-mux models update --prefix lyceum --provider openai \
      --api-key \$LYCEUM_KEY --models-url https://api.lyceum.ai/v1/models --dry-run
  litellm-mux models -f "provider:openai" update --prefix deepinfra \
      --api-key \$DEEPINFRA_KEY --models-url https://api.deepinfra.com/v1/models --dry-run
  litellm-mux models update --prefix novita --api-key \$NOVITA_KEY \
      --models-url https://api.novita.ai/v1/models --price-unit 1m -y`,
	Run: func(cmd *cobra.Command, args []string) {
		cfg := GetConfig()
		apiClient := client.NewClient(cfg.LiteLLMURL, cfg.MasterKey)

		// An explicitly passed --price-unit overrides the per-provider setting
		// in config-file mode; otherwise each provider's price_unit is used.
		priceUnitOverride := ""
		if cmd.Flags().Changed("price-unit") {
			priceUnitOverride = flagUpdatePriceUnit
		}

		if flagUpdateConfig != "" {
			if err := runUpdateMulti(apiClient, priceUnitOverride, flagUpdateDryRun, flagUpdateYes, args, flagUpdateConfig); err != nil {
				fmt.Fprintf(os.Stderr, "Error: %v\n", err)
				os.Exit(1)
			}
			return
		}

		pricePer1M := flagUpdatePriceUnit == "1m"
		if err := runUpdateSingle(apiClient, pricePer1M, flagUpdateDryRun, flagUpdateYes, args); err != nil {
			fmt.Fprintf(os.Stderr, "Error: %v\n", err)
			os.Exit(1)
		}
	},
}

func init() {
	updateModelsCmd.Flags().StringVar(&flagUpdatePrefix, "prefix", "", "LiteLLM model name prefix, e.g. lyceum (models named lyceum/<provider-model-id>)")
	updateModelsCmd.Flags().StringVar(&flagUpdateProvider, "provider", "", "Provider name (matches custom_llm_provider, e.g. openai)")
	updateModelsCmd.Flags().StringVar(&flagUpdateAPIKey, "api-key", "", "Provider API key (required for single-provider mode)")
	updateModelsCmd.Flags().StringVar(&flagUpdateModelsURL, "models-url", "", "Provider models endpoint URL (required for single-provider mode)")
	updateModelsCmd.Flags().StringVar(&flagUpdateAPIBase, "api-base", "", "Only match LiteLLM models with this exact api_base (optional)")
	updateModelsCmd.Flags().StringVar(&flagUpdatePriceUnit, "price-unit", "token", "Price unit from provider: token (default) or 1m")
	updateModelsCmd.Flags().StringVar(&flagUpdateCurrency, "currency", "USD", "Currency to pick when provider lists multiple currencies (e.g. USD, EUR)")
	updateModelsCmd.Flags().StringVar(&flagUpdateInputField, "input-field", "", "Override JSON field for input price")
	updateModelsCmd.Flags().StringVar(&flagUpdateOutputField, "output-field", "", "Override JSON field for output price")
	updateModelsCmd.Flags().StringVar(&flagUpdateCacheReadField, "cache-read-field", "", "Override JSON field for cache read price")
	updateModelsCmd.Flags().StringVar(&flagUpdateCacheWriteField, "cache-write-field", "", "Override JSON field for cache write price")
	updateModelsCmd.Flags().StringVar(&flagUpdateContextField, "context-field", "", "Override JSON field for context window")
	updateModelsCmd.Flags().StringVar(&flagUpdateConfig, "config", "", "Path to YAML config with multiple providers (overrides single-provider flags)")
	updateModelsCmd.Flags().BoolVarP(&flagUpdateDryRun, "dry-run", "n", false, "Show the plan without making changes")
	updateModelsCmd.Flags().BoolVarP(&flagUpdateYes, "yes", "y", false, "Skip confirmation prompt")
	updateModelsCmd.Flags().BoolVar(&flagUpdateForce, "force", false, "Apply updates even if values are already identical (skip change detection)")
	updateModelsCmd.Flags().StringVar(&flagUpdateOutput, "output", "text", "Output format: text (default) or json")
	updateModelsCmd.Flags().StringVar(&flagUpdateWebhookURL, "webhook-url", "", "Webhook URL to send update results (overrides config file)")

	modelsCmd.AddCommand(updateModelsCmd)
}

// updatePlan describes one planned /model/update call.
type updatePlan struct {
	ModelName string
	ModelID   string
	Payload   map[string]interface{}
	Changes   []string
	Matched   bool
	Tried     []string
	Provider  provider.Model
}

	// toPerToken converts a price to per-token, applying the 1M divisor if needed.
func toPerToken(pricePer1M bool, v float64) float64 {
	if pricePer1M {
		return v / 1_000_000
	}
	return v
}

// getCurrentValue retrieves the current value of a field from the model,
// checking both model_info and litellm_params.
func getCurrentValue(m models.ModelData, field string) interface{} {
	if v, ok := m.ModelInfo[field]; ok {
		return v
	}
	if v, ok := m.LitellmParams[field]; ok {
		return v
	}
	return nil
}

// valuesEqual compares two values for equality, handling float64 precision
// by rounding to 1e-12 (beyond per-token precision). Numeric types are
// compared as float64 to handle JSON (float64) vs Go int/int64.
func valuesEqual(a, b interface{}) bool {
	if a == nil || b == nil {
		return a == b
	}
	// Normalize numeric types to float64 for comparison
	af, aok := toFloat64(a)
	bf, bok := toFloat64(b)
	if aok && bok {
		diff := af - bf
		if diff < 0 {
			diff = -diff
		}
		return diff < 1e-12
	}
	switch av := a.(type) {
	case string:
		bv, ok := b.(string)
		return ok && av == bv
	default:
		return fmt.Sprintf("%v", a) == fmt.Sprintf("%v", b)
	}
}

func toFloat64(v interface{}) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, true
	case float32:
		return float64(n), true
	case int:
		return float64(n), true
	case int64:
		return float64(n), true
	case int32:
		return float64(n), true
	case int16:
		return float64(n), true
	case int8:
		return float64(n), true
	case uint:
		return float64(n), true
	case uint64:
		return float64(n), true
	case uint32:
		return float64(n), true
	case uint16:
		return float64(n), true
	case uint8:
		return float64(n), true
	default:
		return 0, false
	}
}

// runUpdateSingle handles the classic single-provider mode via CLI flags.
func runUpdateSingle(apiClient *client.Client, pricePer1M bool, dryRun, yes bool, args []string) error {
	if flagUpdateAPIKey == "" {
		return fmt.Errorf("--api-key is required")
	}
	if flagUpdateModelsURL == "" {
		return fmt.Errorf("--models-url is required")
	}
	if flagUpdatePrefix == "" && flagUpdateProvider == "" && len(flagModelsFilters) == 0 && len(args) == 0 {
		return fmt.Errorf("provide at least one selector (--prefix, --provider, -f filter, or model names)")
	}

	pc := providerconfig.ProviderConfig{
		APIKey:          flagUpdateAPIKey,
		ModelsURL:       flagUpdateModelsURL,
		Prefix:          flagUpdatePrefix,
		Provider:        flagUpdateProvider,
		APIBase:         flagUpdateAPIBase,
		Currency:        flagUpdateCurrency,
		PriceUnit:       flagUpdatePriceUnit,
		InputField:      flagUpdateInputField,
		OutputField:     flagUpdateOutputField,
		CacheReadField:  flagUpdateCacheReadField,
		CacheWriteField: flagUpdateCacheWriteField,
		ContextField:    flagUpdateContextField,
	}

	formatter := output.NewFormatter(output.OutputFormat(flagUpdateOutput), rootCmd.Version)
	
	_, _, providerResult, err := processProvider(apiClient, pc, pricePer1M, dryRun, yes, flagUpdateForce, args)
	if err != nil {
		return err
	}

	// Build and output the result
	result := output.BuildUpdateResult(rootCmd.Version, []output.ProviderUpdateResult{providerResult})
	outputStr, err := formatter.FormatUpdateResult(result)
	if err != nil {
		return fmt.Errorf("failed to format output: %w", err)
	}

	if flagUpdateOutput == "json" {
		fmt.Println(outputStr)
	}

	// Send webhook if URL provided
	if flagUpdateWebhookURL != "" {
		webhookConfig := &providerconfig.WebhookConfig{
			URL: flagUpdateWebhookURL,
		}
		sender := webhook.NewSender(webhookConfig)
		if sender != nil {
			payload, _ := json.Marshal(result)
			if err := sender.Send(payload); err != nil {
				fmt.Fprintf(os.Stderr, "Webhook delivery failed: %v\n", err)
			}
		}
	}

	return nil
}

// runUpdateMulti loads providers from a YAML config and processes each one.
// priceUnitOverride, when non-empty, overrides each provider's price_unit.
func runUpdateMulti(apiClient *client.Client, priceUnitOverride string, dryRun, yes bool, args []string, configPath string) error {
	providers, webhookConfig, err := providerconfig.Load(configPath)
	if err != nil {
		return err
	}
	if len(providers) == 0 {
		fmt.Println("No providers configured.")
		return nil
	}

	// Override webhook URL from CLI flag if provided
	if flagUpdateWebhookURL != "" && webhookConfig != nil {
		webhookConfig.URL = flagUpdateWebhookURL
	}

	formatter := output.NewFormatter(output.OutputFormat(flagUpdateOutput), rootCmd.Version)
	
	var providerResults []output.ProviderUpdateResult
	totalApplied := 0
	totalPlans := 0
	for _, pc := range providers {
		if pc.Name == "" {
			pc.Name = pc.ModelsURL
		}
		fmt.Printf("\n=== Provider: %s ===\n", pc.Name)
		priceUnit := pc.PriceUnit
		if priceUnitOverride != "" {
			priceUnit = priceUnitOverride
		}
		applied, plans, providerResult, err := processProvider(apiClient, pc, priceUnit == "1m", dryRun, yes, flagUpdateForce, args)
		if err != nil {
			fmt.Fprintf(os.Stderr, "Error processing provider %s: %v\n", pc.Name, err)
			continue
		}
		totalApplied += applied
		totalPlans += plans
		providerResults = append(providerResults, providerResult)
	}

	// Build and output the result
	result := output.BuildUpdateResult(rootCmd.Version, providerResults)
	outputStr, err := formatter.FormatUpdateResult(result)
	if err != nil {
		return fmt.Errorf("failed to format output: %w", err)
	}

	if flagUpdateOutput == "json" {
		fmt.Println(outputStr)
	}

	// Send webhook if configured
	if webhookConfig != nil && webhookConfig.URL != "" {
		sender := webhook.NewSender(webhookConfig)
		if sender != nil {
			payload, _ := json.Marshal(result)
			if err := sender.Send(payload); err != nil {
				fmt.Fprintf(os.Stderr, "Webhook delivery failed: %v\n", err)
			}
		}
	}

	fmt.Printf("\n=== Summary: %d of %d update(s) applied across all providers ===\n", totalApplied, totalPlans)
	return nil
}

// convertPlans converts internal updatePlan slice to output.UpdatePlan slice.
func convertPlans(plans []updatePlan) []output.UpdatePlan {
	result := make([]output.UpdatePlan, len(plans))
	for i, p := range plans {
		result[i] = output.UpdatePlan{
			ModelName: p.ModelName,
			ModelID:   p.ModelID,
			Payload:   p.Payload,
			Changes:   p.Changes,
			Matched:   p.Matched,
			Tried:     p.Tried,
			Provider: output.ProviderModel{
				ID:                     p.Provider.ID,
				CanonicalName:          p.Provider.CanonicalName,
				InputCostPerToken:      p.Provider.InputCostPerToken,
				OutputCostPerToken:     p.Provider.OutputCostPerToken,
				CacheReadCostPerToken:  p.Provider.CacheReadCostPerToken,
				CacheWriteCostPerToken: p.Provider.CacheWriteCostPerToken,
				ContextWindow:          p.Provider.ContextWindow,
				MaxOutputTokens:        p.Provider.MaxOutputTokens,
			},
		}
	}
	return result
}

// convertProvModels converts provider.Model map to output.ProviderModel map.
func convertProvModels(provByID map[string]provider.Model) map[string]output.ProviderModel {
	result := make(map[string]output.ProviderModel, len(provByID))
	for k, v := range provByID {
		result[k] = output.ProviderModel{
			ID:                     v.ID,
			CanonicalName:          v.CanonicalName,
			InputCostPerToken:      v.InputCostPerToken,
			OutputCostPerToken:     v.OutputCostPerToken,
			CacheReadCostPerToken:  v.CacheReadCostPerToken,
			CacheWriteCostPerToken: v.CacheWriteCostPerToken,
			ContextWindow:          v.ContextWindow,
			MaxOutputTokens:        v.MaxOutputTokens,
		}
	}
	return result
}

// processProvider executes the fetch / match / plan / apply flow for one
// provider. It returns (applied, planned, providerResult, error).
func processProvider(apiClient *client.Client, pc providerconfig.ProviderConfig, pricePer1M bool, dryRun, yes, force bool, args []string) (int, int, output.ProviderUpdateResult, error) {
	if pc.APIKey == "" {
		return 0, 0, output.ProviderUpdateResult{}, fmt.Errorf("api_key is required for provider %s", pc.Name)
	}
	if pc.ModelsURL == "" {
		return 0, 0, output.ProviderUpdateResult{}, fmt.Errorf("models_url is required for provider %s", pc.Name)
	}
	if pc.Prefix == "" && pc.Provider == "" && len(flagModelsFilters) == 0 && len(args) == 0 {
		return 0, 0, output.ProviderUpdateResult{}, fmt.Errorf("provide at least one selector (--prefix, --provider, -f filter, or model names) for provider %s", pc.Name)
	}

	currency := pc.Currency
	if currency == "" {
		currency = "USD"
	}

	// 1. Fetch provider models
	priceUnit := pc.PriceUnit
	if priceUnit == "" {
		priceUnit = "token"
	}
	provModels, err := provider.List(pc.ModelsURL, pc.APIKey, provider.Options{
		InputField:      pc.InputField,
		OutputField:     pc.OutputField,
		CacheReadField:  pc.CacheReadField,
		CacheWriteField: pc.CacheWriteField,
		ContextField:    pc.ContextField,
		Currency:        currency,
		PriceUnit:       priceUnit,
	})
	if err != nil {
		return 0, 0, output.ProviderUpdateResult{}, fmt.Errorf("failed to fetch provider models: %w", err)
	}
	if len(provModels) == 0 {
		fmt.Println("No models returned by provider.")
		return 0, 0, output.ProviderUpdateResult{}, nil
	}

	// Index provider models by id for lookup.
	// Also index by canonical name (e.g., Requesty aggregator models).
	provByID := make(map[string]provider.Model, len(provModels)*2)
	for _, m := range provModels {
		if m.ID != "" {
			provByID[m.ID] = m
		}
		if m.CanonicalName != "" {
			provByID[m.CanonicalName] = m
		}
	}

	// 2. Fetch LiteLLM models
	resp := fetchModels(apiClient)

	// 3. Select the LiteLLM models belonging to this provider.
	// api_base is only used for matching when explicitly configured; many
	// setups route via credentials so models often have no api_base set.
	selected := selectProviderModels(resp, pc.Prefix, pc.Provider, pc.APIBase, args)
	if len(selected) == 0 {
		fmt.Println("No matching LiteLLM models found for this provider.")
		return 0, 0, output.ProviderUpdateResult{}, nil
	}

	// 4. Build update plans: match LiteLLM model to provider model by model id.
	var plans []updatePlan
	for _, m := range selected {
		modelID, _ := m.ModelInfo["id"].(string)
		if modelID == "" {
			modelID, _ = m.ModelInfo["model_id"].(string)
		}

		triedIDs := providerModelIDCandidates(m, pc.Prefix, pc.Provider)
		var pm provider.Model
		found := false
		for _, id := range triedIDs {
			if p, ok := provByID[id]; ok {
				pm = p
				found = true
				break
			}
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

		var changes []string

		if found {
			if pm.InputCostPerToken != nil {
				val := toPerToken(pricePer1M, *pm.InputCostPerToken)
				cur := getCurrentValue(m, "input_cost_per_token")
				if force || !valuesEqual(cur, val) {
					miCopy["input_cost_per_token"] = val
					lpCopy["input_cost_per_token"] = val
					changes = append(changes, "INPUT: "+formatChangePer1M(cur, val))
				}
			}
			if pm.OutputCostPerToken != nil {
				val := toPerToken(pricePer1M, *pm.OutputCostPerToken)
				cur := getCurrentValue(m, "output_cost_per_token")
				if force || !valuesEqual(cur, val) {
					miCopy["output_cost_per_token"] = val
					lpCopy["output_cost_per_token"] = val
					changes = append(changes, "OUTPUT: "+formatChangePer1M(cur, val))
				}
			}
			if pm.CacheReadCostPerToken != nil {
				val := toPerToken(pricePer1M, *pm.CacheReadCostPerToken)
				cur := getCurrentValue(m, "cache_read_input_token_cost")
				if force || !valuesEqual(cur, val) {
					miCopy["cache_read_input_token_cost"] = val
					lpCopy["cache_read_input_token_cost"] = val
					changes = append(changes, "CACHE READ: "+formatChangePer1M(cur, val))
				}
			}
			if pm.CacheWriteCostPerToken != nil {
				val := toPerToken(pricePer1M, *pm.CacheWriteCostPerToken)
				cur := getCurrentValue(m, "cache_creation_input_token_cost")
				if force || !valuesEqual(cur, val) {
					miCopy["cache_creation_input_token_cost"] = val
					lpCopy["cache_creation_input_token_cost"] = val
					changes = append(changes, "CACHE WRITE: "+formatChangePer1M(cur, val))
				}
			}
			if pm.ContextWindow != nil {
				ctx := *pm.ContextWindow
				cur := getCurrentValue(m, "max_input_tokens")
				if force || !valuesEqual(cur, ctx) {
					miCopy["max_input_tokens"] = ctx
					changes = append(changes, fmt.Sprintf("CONTEXT: %s → %d tokens", formatInt(cur), ctx))
				}
			}
			if pm.MaxOutputTokens != nil {
				mo := *pm.MaxOutputTokens
				curOut := getCurrentValue(m, "max_output_tokens")
				curTok := getCurrentValue(m, "max_tokens")
				if force || !valuesEqual(curOut, mo) || !valuesEqual(curTok, mo) {
					miCopy["max_output_tokens"] = mo
					miCopy["max_tokens"] = mo
					lpCopy["max_tokens"] = mo
					changes = append(changes, fmt.Sprintf("MAX OUTPUT: %s → %d tokens", formatInt(curOut), mo))
				}
			}
		}

		payload := map[string]interface{}{
			"model_info":     miCopy,
			"litellm_params": lpCopy,
		}
		if modelID != "" && modelID != "-" {
			miCopy["id"] = modelID
		}

		// Only include in plan if: not matched (info), or matched with actual changes (or --force).
		includeInPlan := !found || force || len(changes) > 0
		if includeInPlan {
			plans = append(plans, updatePlan{
				ModelName: enableModelDisplayName(m),
				ModelID:   modelID,
				Payload:   payload,
				Changes:   changes,
				Matched:   found,
				Tried:     triedIDs,
				Provider:  pm,
			})
		}
	}

	fmt.Printf("Fetched %d provider model(s), %d LiteLLM model(s) selected for this provider.\n", len(provModels), len(selected))
	fmt.Println("Planned updates:")
	fmt.Println(strings.Repeat("-", 70))
	for _, p := range plans {
		status := "no match"
		if p.Matched {
			status = "update"
		} else if len(p.Tried) > 0 {
			status = "no match; tried " + strings.Join(p.Tried, ", ")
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

	if dryRun {
		fmt.Println("[Dry-Run] Nothing was changed.")
		providerResult := output.BuildProviderUpdateResult(pc.Name, convertPlans(plans), convertProvModels(provByID), true)
		return 0, len(plans), providerResult, nil
	}

	if !yes {
		fmt.Printf("Do you want to apply these updates? [y/N]: ")
		reader := bufio.NewReader(os.Stdin)
		input, _ := reader.ReadString('\n')
		input = strings.TrimSpace(strings.ToLower(input))
		if input != "y" && input != "yes" {
			fmt.Println("Aborted.")
			providerResult := output.BuildProviderUpdateResult(pc.Name, convertPlans(plans), convertProvModels(provByID), false)
			return 0, len(plans), providerResult, nil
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
	providerResult := output.BuildProviderUpdateResult(pc.Name, convertPlans(plans), convertProvModels(provByID), false)
	return applied, len(plans), providerResult, nil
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

// formatChangePer1M renders old→new for per-token costs in $/1M.
func formatChangePer1M(oldVal, newVal interface{}) string {
	oldStr := formatPerTokenOrNone(oldVal)
	newStr := formatCostPer1MValue(newVal)
	return oldStr + " → " + newStr
}

// formatCostPer1MValue formats a per-token value (float64 or int) as $/1M.
func formatCostPer1MValue(v interface{}) string {
	var f float64
	switch n := v.(type) {
	case float64:
		f = n
	case int:
		f = float64(n)
	case int64:
		f = float64(n)
	default:
		return "?"
	}
	return formatCostPer1M(f)
}

// formatPerTokenOrNone formats a current value as $/1M, or "unset" if nil/0.
func formatPerTokenOrNone(v interface{}) string {
	if v == nil {
		return "unset"
	}
	switch n := v.(type) {
	case float64:
		if n == 0 {
			return "unset"
		}
		return formatCostPer1M(n)
	case int:
		if n == 0 {
			return "unset"
		}
		return formatCostPer1M(float64(n))
	case int64:
		if n == 0 {
			return "unset"
		}
		return formatCostPer1M(float64(n))
	default:
		return fmt.Sprintf("%v", v)
	}
}

// formatInt formats an int value or "unset" if nil/0.
func formatInt(v interface{}) string {
	if v == nil {
		return "unset"
	}
	switch n := v.(type) {
	case int:
		if n == 0 {
			return "unset"
		}
		return strconv.Itoa(n)
	case int64:
		if n == 0 {
			return "unset"
		}
		return strconv.FormatInt(n, 10)
	case float64:
		if n == 0 {
			return "unset"
		}
		return strconv.FormatFloat(n, 'f', -1, 64)
	default:
		return fmt.Sprintf("%v", v)
	}
}

// providerModelIDCandidates derives candidate provider model ids for a
// LiteLLM model, in match priority order:
//  1. the model name with the configured prefix stripped
//  2. litellm_params.model as-is
//  3. litellm_params.model with the prefix stripped
//  4. litellm_params.model with the provider name stripped
//  5. the model name as-is
//  6. canonical name (last path segment before @, for aggregators like Requesty)
func providerModelIDCandidates(m models.ModelData, prefix, providerName string) []string {
	var ids []string
	add := func(s string) {
		s = strings.TrimSpace(s)
		if s == "" {
			return
		}
		for _, existing := range ids {
			if existing == s {
				return
			}
		}
		ids = append(ids, s)
	}

	name := enableModelDisplayName(m)
	if prefix != "" && strings.HasPrefix(name, prefix+"/") {
		add(strings.TrimPrefix(name, prefix+"/"))
	}
	if v, ok := m.LitellmParams["model"].(string); ok && v != "" {
		add(v)
		if prefix != "" && strings.HasPrefix(v, prefix+"/") {
			add(strings.TrimPrefix(v, prefix+"/"))
		}
		if providerName != "" && strings.HasPrefix(v, providerName+"/") {
			add(strings.TrimPrefix(v, providerName+"/"))
		}
	}
	add(name)

	// Canonical name: last path segment before any @ suffix.
	// e.g., "requesty/deepseek/deepseek-v4.1-flash-1214@eu" -> "deepseek-v4.1-flash-1214"
	canonical := extractCanonicalName(name)
	if canonical != "" {
		add(canonical)
	}
	if v, ok := m.LitellmParams["model"].(string); ok && v != "" {
		canonical = extractCanonicalName(v)
		if canonical != "" {
			add(canonical)
		}
	}

	return ids
}

// extractCanonicalName extracts the base model name from a qualified name.
// Handles: "prefix/provider/model@suffix" -> "model"
func extractCanonicalName(s string) string {
	// Remove any @suffix
	if idx := strings.Index(s, "@"); idx >= 0 {
		s = s[:idx]
	}
	// Take the last path segment
	parts := strings.Split(s, "/")
	if len(parts) > 0 {
		return parts[len(parts)-1]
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
