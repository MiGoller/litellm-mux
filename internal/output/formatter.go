package output

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// OutputFormat represents the output format.
type OutputFormat string

const (
	OutputFormatText OutputFormat = "text"
	OutputFormatJSON OutputFormat = "json"
)

// ChangeField represents a changed field with old and new values.
type ChangeField struct {
	Old interface{} `json:"old"`
	New interface{} `json:"new"`
}

// ModelChange represents a change to a model.
type ModelChange struct {
	Model   string                 `json:"model"`
	Action  string                 `json:"action"` // added, removed, changed
	Fields  map[string]ChangeField `json:"fields,omitempty"`
}

// ProviderChanges contains changes for a single provider.
type ProviderChanges struct {
	Name    string         `json:"name"`
	Summary ProviderSummary `json:"summary"`
	Changes []ModelChange  `json:"changes"`
}

// ProviderSummary contains summary counts for a provider.
type ProviderSummary struct {
	Added    int `json:"added"`
	Removed  int `json:"removed"`
	Changed  int `json:"changed"`
	Unchanged int `json:"unchanged"`
}

// UpdateResult contains the complete update result for all providers.
type UpdateResult struct {
	Version   string            `json:"version"`
	Timestamp string            `json:"timestamp"`
	Summary   ProviderSummary   `json:"summary"`
	Providers []ProviderChanges `json:"providers"`
}

// Formatter handles formatting of update results.
type Formatter struct {
	format OutputFormat
	version string
}

// NewFormatter creates a new formatter.
func NewFormatter(format OutputFormat, version string) *Formatter {
	return &Formatter{
		format: format,
		version: version,
	}
}

// FormatUpdateResult formats the update result.
func (f *Formatter) FormatUpdateResult(result *UpdateResult) (string, error) {
	switch f.format {
	case OutputFormatJSON:
		return f.formatJSON(result)
	case OutputFormatText:
		return f.formatText(result), nil
	default:
		return "", fmt.Errorf("unknown output format: %s", f.format)
	}
}

// formatJSON formats the result as JSON.
func (f *Formatter) formatJSON(result *UpdateResult) (string, error) {
	data, err := json.MarshalIndent(result, "", "  ")
	if err != nil {
		return "", err
	}
	return string(data), nil
}

// formatText formats the result as human-readable text.
func (f *Formatter) formatText(result *UpdateResult) string {
	var b strings.Builder
	b.WriteString(fmt.Sprintf("litellm-mux %s - Update Summary\n", f.version))
	b.WriteString(fmt.Sprintf("Timestamp: %s\n\n", result.Timestamp))
	
	b.WriteString(fmt.Sprintf("Global Summary: Added=%d Removed=%d Changed=%d Unchanged=%d\n\n",
		result.Summary.Added, result.Summary.Removed, result.Summary.Changed, result.Summary.Unchanged))
	
	for _, p := range result.Providers {
		b.WriteString(fmt.Sprintf("Provider: %s\n", p.Name))
		b.WriteString(fmt.Sprintf("  Summary: Added=%d Removed=%d Changed=%d Unchanged=%d\n",
			p.Summary.Added, p.Summary.Removed, p.Summary.Changed, p.Summary.Unchanged))
		if len(p.Changes) > 0 {
			b.WriteString("  Changes:\n")
			for _, ch := range p.Changes {
				b.WriteString(fmt.Sprintf("    - %s [%s]\n", ch.Model, ch.Action))
				for field, vals := range ch.Fields {
					b.WriteString(fmt.Sprintf("      %s: %v → %v\n", field, vals.Old, vals.New))
				}
			}
		} else {
			b.WriteString("  Changes: (none)\n")
		}
		b.WriteString("\n")
	}
	return b.String()
}

// BuildUpdateResult builds an UpdateResult from the update plans.
func BuildUpdateResult(version string, providerResults []ProviderUpdateResult) *UpdateResult {
	result := &UpdateResult{
		Version:   version,
		Timestamp: time.Now().UTC().Format(time.RFC3339),
		Summary:   ProviderSummary{},
		Providers: make([]ProviderChanges, 0, len(providerResults)),
	}

	for _, pr := range providerResults {
		pc := ProviderChanges{
			Name:    pr.Name,
			Summary: pr.Summary,
			Changes: pr.Changes,
		}
		result.Providers = append(result.Providers, pc)
		result.Summary.Added += pr.Summary.Added
		result.Summary.Removed += pr.Summary.Removed
		result.Summary.Changed += pr.Summary.Changed
		result.Summary.Unchanged += pr.Summary.Unchanged
	}

	return result
}

// ProviderUpdateResult contains the result for a single provider.
type ProviderUpdateResult struct {
	Name    string
	Summary ProviderSummary
	Changes []ModelChange
}

// ChangeType represents the type of change.
type ChangeType string

const (
	ChangeTypeAdded   ChangeType = "added"
	ChangeTypeRemoved ChangeType = "removed"
	ChangeTypeChanged ChangeType = "changed"
)

// CreateModelChange creates a ModelChange from update plan data.
func CreateModelChange(modelName string, changeType ChangeType, fields map[string]ChangeField) ModelChange {
	return ModelChange{
		Model:  modelName,
		Action: string(changeType),
		Fields: fields,
	}
}

// BuildProviderUpdateResult builds a ProviderUpdateResult from the processing data.
func BuildProviderUpdateResult(name string, plans []UpdatePlan, allProviderModels map[string]ProviderModel, dryRun bool) ProviderUpdateResult {
	var changes []ModelChange
	added := 0
	changed := 0
	unchanged := 0

	for _, p := range plans {
		if !p.Matched {
			// Model not found in provider - could be considered "added" if new
			// For now, we don't track this as a change since it's a LiteLLM model without provider match
			continue
		}

		if len(p.Changes) > 0 {
			fields := make(map[string]ChangeField)
			for _, ch := range p.Changes {
				// Parse the change string to extract field name and values
				// Format: "FIELD: old → new"
				parts := strings.SplitN(ch, ": ", 2)
				if len(parts) == 2 {
					fieldName := strings.ToLower(parts[0])
					// Parse the old → new values
					values := strings.Split(parts[1], " → ")
					if len(values) == 2 {
						fields[fieldName] = ChangeField{Old: strings.TrimSpace(values[0]), New: strings.TrimSpace(values[1])}
					} else {
						fields[fieldName] = ChangeField{Old: parts[1], New: ""}
					}
				}
			}
			changes = append(changes, ModelChange{
				Model:  p.ModelName,
				Action: string(ChangeTypeChanged),
				Fields: fields,
			})
			changed++
		} else {
			unchanged++
		}
	}

	return ProviderUpdateResult{
		Name: name,
		Summary: ProviderSummary{
			Added:     added,
			Removed:   0,
			Changed:   changed,
			Unchanged: unchanged,
		},
		Changes: changes,
	}
}

// UpdatePlan represents a planned update.
type UpdatePlan struct {
	ModelName string
	ModelID   string
	Payload   map[string]interface{}
	Changes   []string
	Matched   bool
	Tried     []string
	Provider  ProviderModel
}

// ProviderModel represents a provider model with pricing info.
type ProviderModel struct {
	ID                      string
	CanonicalName           string
	InputCostPerToken       *float64
	OutputCostPerToken      *float64
	CacheReadCostPerToken   *float64
	CacheWriteCostPerToken  *float64
	ContextWindow           *int
	MaxOutputTokens         *int
}

// CheckResult represents the result of a model reachability check.
type CheckResult struct {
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

// CheckSummary contains summary counts for a check.
type CheckSummary struct {
	Total       int `json:"total"`
	Reachable   int `json:"reachable"`
	Unreachable int `json:"unreachable"`
}

// CheckOutput contains the complete check result.
type CheckOutput struct {
	Version   string       `json:"version"`
	Timestamp string       `json:"timestamp"`
	Mode      string       `json:"mode"`
	Summary   CheckSummary `json:"summary"`
	Results   []CheckResult `json:"results"`
}

// FormatCheckOutput formats the check output.
func (f *Formatter) FormatCheckOutput(result *CheckOutput) (string, error) {
	switch f.format {
	case OutputFormatJSON:
		return f.formatCheckJSON(result)
	case OutputFormatText:
		return f.formatCheckText(result), nil
	default:
		return "", fmt.Errorf("unknown output format: %s", f.format)
	}
}

// formatCheckJSON formats the check result as JSON.
func (f *Formatter) formatCheckJSON(result *CheckOutput) (string, error) {
	data, err := json.MarshalIndent(result, "", "  ")
	if err != nil {
		return "", err
	}
	return string(data), nil
}

// formatCheckText formats the check result as human-readable text (minimal, for JSON fallback).
func (f *Formatter) formatCheckText(result *CheckOutput) string {
	var b strings.Builder
	b.WriteString(fmt.Sprintf("litellm-mux %s - Check Summary\n", f.version))
	b.WriteString(fmt.Sprintf("Timestamp: %s\n", result.Timestamp))
	b.WriteString(fmt.Sprintf("Mode: %s\n\n", result.Mode))
	b.WriteString(fmt.Sprintf("Summary: Total=%d Reachable=%d Unreachable=%d\n\n",
		result.Summary.Total, result.Summary.Reachable, result.Summary.Unreachable))
	
	for _, r := range result.Results {
		status := "OK"
		if !r.Reachable {
			status = "UNREACHABLE"
		}
		b.WriteString(fmt.Sprintf("  %s: %s (%s) - %s\n", r.ModelName, r.Provider, r.Credential, status))
		if r.Reason != "" {
			b.WriteString(fmt.Sprintf("    Reason: %s\n", r.Reason))
		}
	}
	return b.String()
}

// countReachable counts the number of reachable results.
func countReachable(results []CheckResult) int {
	n := 0
	for _, r := range results {
		if r.Reachable {
			n++
		}
	}
	return n
}

// countUnreachable counts the number of unreachable results.
func countUnreachable(results []CheckResult) int {
	n := 0
	for _, r := range results {
		if !r.Reachable {
			n++
		}
	}
	return n
}