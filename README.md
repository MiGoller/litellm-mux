# litellm-mux

A Go-based CLI and proxy tool for managing models on [LiteLLM](https://docs.litellm.ai/) proxy gateways.

`litellm-mux` lets you list, delete, copy/multiplex, enable/disable, manage tags, guardrails, and set token pricing (including cache read/write costs) on a LiteLLM proxy.

## Features

- **List models** (`models ls`) with selectable columns: provider, provider model string, LiteLLM model ID, tags, guardrails, status, max tokens, **max input**, **max output**, **TPM**, **RPM**, input/output costs, cache read/write costs, mode, API base, and credential
- **Check models** (`models check`) to verify models are configured and reachable, optionally sending a minimal completion request (`--online`) and auto-tagging/disabling unreachable models (`--tag-on-failure`)
- **JSON output** (`--output json`) for `models update` and `models check` with structured results for all providers
- **Webhook notifications** (`--webhook-url` or config file) to send update/check results to external endpoints (n8n, Discord, Mattermost, etc.) with HMAC signing and retry logic
- **Filtering** with reusable regex filters, optionally scoped to any column (e.g. `provider:deepinfra`, `status:active`), including negation (`provider:!gemini`)
- **Delete models** (`models rm`) by exact name/ID or by filter, with dry-run and confirmation prompt
- **Copy / multiplex models** (`models copy`) to another provider or credential, optionally fanning out across all other credentials of the target provider
- **Enable / Disable models** (`models enable` / `models disable`) to block or unblock model access without deleting historical data
- **Manage tags** (`models tags`) and **Guardrails** (`models guardrails`) with before/after plans
- **Manage model pricing / costs** (`models costs set`) to set per-token pricing (input, output, cache read, cache write) per 1M tokens
- **Dry-run support** for all destructive or mutating operations (`-n` / `--dry-run`)
- Configuration via CLI flags, environment variables, or `.env` file

## Installation

### Prerequisites

- Go 1.22 or later

### Build from source

```bash
git clone https://github.com/MiGoller/litellm-mux.git
cd litellm-mux
go build -o litellm-mux ./cmd/litellm-mux/main.go
```

## Configuration

`litellm-mux` needs the URL of your LiteLLM gateway and its master key. They are resolved in this order (highest priority first):

1. CLI flags: `--url`, `--master-key`
2. Environment variables: `LITELLM_URL`, `MASTER_KEY` (or `LITELLM_MASTER_KEY`)
3. `.env` file in the working directory

> ⚠️ Never commit `.env` files or credentials. `.gitignore` already excludes them.

## Usage

```text
litellm-mux [command] --url <URL> --master-key <KEY>
```

### List models

```bash
# Minimal view (model name + provider)
litellm-mux models ls -l

# All columns (including guardrails, status, and cache costs)
litellm-mux models ls -a

# Specific columns
litellm-mux models ls --id --tags --status --costs

# Model names only, on one line (handy for scripting)
litellm-mux models ls -1

# Collapse duplicates (same name + provider from load-balanced deployments)
litellm-mux models ls -u

# Filter by regex, optionally column-scoped
litellm-mux models ls "gemini" "provider:deepinfra" "status:active"
```

Available flags for `models ls`: `-l/--minimal`, `--id`, `--model-string`, `--tags`, `--guardrails`, `--status`, `--tokens`, `--rate-limits`, `--costs`, `--mode`, `--api-base`, `--credential`, `-a/--all`, `-1/--oneline`, `-u/--unique`.

### Delete models

```bash
# Preview what would be deleted
litellm-mux models rm -n "my-model" -f "provider:openrouter"

# Delete by name or ID (asks for confirmation unless -y is given)
litellm-mux models rm "my-model"

# Delete everything matching a filter
litellm-mux models rm -f "provider:deepinfra" -y
```

Filters use the same syntax everywhere: either a bare regex matched against all columns, or `column:regex`. Multiple filters are combined with logical AND.

### Enable / Disable models

```bash
# Disable models matching a filter
litellm-mux models -f "provider:openrouter" disable --dry-run
litellm-mux models -f "provider:openrouter" disable -y

# Enable models
litellm-mux models -f "provider:openrouter" enable
```

### Manage tags and guardrails

```bash
# Add tags
litellm-mux models -f "provider:deepinfra" tags add -t "paid" -t "team:dev"

# Assign guardrails
litellm-mux models -f "provider:gemini" guardrails add --guardrail "my-guardrail"
```

### Set model pricing / costs

```bash
# Set input, output, cache read and cache write costs per 1M tokens
litellm-mux models -f "provider:gemini" costs set --input 0.15 --output 0.60 --cache-read 0.03 --cache-write 0.07
```

### Sync provider prices and context (`models update`)

For OpenAI-compatible providers (e.g. Lyceum, Requesty) that you had to add as
custom providers, `litellm-mux` can fetch the provider's model list together
with its pricing and context information and sync it into the matching
LiteLLM models (`/model/update`).

```bash
# Dry-run: preview what would be updated (models named lyceum/<provider-model-id>)
litellm-mux models update --prefix lyceum --provider openai \
    --api-key "$LYCEUM_KEY" \
    --models-url https://api.lyceum.ai/v1/models \
    --dry-run

# Apply the price / context sync
litellm-mux models update --prefix lyceum --provider openai \
    --api-key "$LYCEUM_KEY" \
    --models-url https://api.lyceum.ai/v1/models -y

# Scope to a subset of LiteLLM models with a filter
litellm-mux models -f "provider:openai" update --prefix deepinfra \
    --api-key "$DEEPINFRA_KEY" \
    --models-url https://api.deepinfra.com/v1/models

# Provider lists prices per 1M tokens instead of per token
litellm-mux models update --prefix novita --provider openai \
    --api-key "$NOVITA_KEY" \
    --models-url https://api.novita.ai/v1/models \
    --price-unit 1m

# Multiple providers via config file (api_key_env reads from environment)
litellm-mux models update --config providers.yaml --dry-run
litellm-mux models update --config providers.yaml -y
```

How it works:

1. `GET <models-url>` is called with `Authorization: Bearer <api-key>` and the
   model list is parsed (OpenAI-compatible `{"data": [...]}` or a bare array).
2. For each provider model, input/output price (per token) and the context
   window are extracted. Supported formats include flat fields
   (`pricing.prompt` / `pricing.completion`, `input_cost_per_token` /
   `output_cost_per_token`) and structured modality pricing (e.g. Lyceum:
   `input_modalities[].pricing[]` / `output_modalities[].pricing[]` with
   `meter`, `unit_price` and `currency`). Cache read/write costs and
   `max_output_tokens` are picked up as well. When a provider lists multiple
   currencies, `--currency` (default `USD`) selects which one to use. Field
   names can be overridden with `--input-field`, `--output-field`,
   `--cache-read-field`, `--cache-write-field` and `--context-field`.
3. LiteLLM models are selected for the provider via `--prefix` (models named
   `<prefix>/<provider-model-id>`), `--provider` (`custom_llm_provider`,
   typically `openai`), `--api-base` (exact `api_base` match, optional),
   positional model names/IDs, or the persistent `-f` filter. At least one
   selector is required.
4. With `--prefix` the LiteLLM model name is stripped of the prefix to obtain
   the provider model id, which is matched against a model from the provider's
   list. Its `input_cost_per_token`, `output_cost_per_token`,
   `cache_read_input_token_cost`, `cache_creation_input_token_cost`,
   `max_tokens`, `max_input_tokens` and `max_output_tokens` are then updated
   via `/model/update`.
5. Use `--dry-run` to inspect the plan, `--yes` to skip the confirmation
   prompt.

#### Multiple providers via config file (`--config`)

Instead of repeating flags per provider, you can list all providers in a YAML
config file and process them in one invocation:

```yaml
providers:
  - name: lyceum
    api_key_env: LYCEUM_KEY
    models_url: https://api.lyceum.ai/v1/models
    prefix: lyceum
    provider: openai
    currency: USD
    price_unit: token
  - name: deepinfra
    api_key_env: DEEPINFRA_KEY
    models_url: https://api.deepinfra.com/v1/models
    provider: deepinfra
    currency: USD
    price_unit: 1m
  - name: novita
    api_key: sk-novita-...
    models_url: https://api.novita.ai/v1/models
    prefix: novita
    provider: openai
    currency: USD
```

```bash
# Dry-run across all configured providers
litellm-mux models update --config providers.yaml --dry-run

# Apply all updates
litellm-mux models update --config providers.yaml -y
```

#### JSON output and webhook notifications

`models update` supports structured JSON output and webhook delivery:

```bash
# JSON output (machine-readable)
litellm-mux models update --config providers.yaml --output json

# Send results to webhook (overrides config file)
litellm-mux models update --config providers.yaml --webhook-url https://n8n.example/webhook/litellm-mux
```

The JSON payload includes per-provider summaries and detailed changes:
```json
{
  "version": "0.5.1",
  "timestamp": "2026-12-18T13:33:32Z",
  "summary": { "added": 0, "removed": 0, "changed": 3, "unchanged": 0 },
  "providers": [
    {
      "name": "openrouter",
      "summary": { "added": 0, "removed": 0, "changed": 3, "unchanged": 0 },
      "changes": [
        {
          "model": "openrouter/meta/muse-ember-1.1",
          "action": "changed",
          "fields": { "max output": { "old": "unset", "new": "943718 tokens" } }
        }
      ]
    }
  ]
}
```

Webhook configuration in `providers.yaml` (optional):
```yaml
webhook:
  url: "https://n8n.example/webhook/litellm-mux"
  secret: "hmac-secret"          # for X-Signature header (HMAC-SHA256)
  headers:
    X-Custom: "value"
  retry:
    max_attempts: 3
    backoff_seconds: 5
  timeout_seconds: 10
```

Webhook delivery includes:
- `Content-Type: application/json`
- `X-Litellm-Mux-Version` header
- `X-Signature: sha256=<hmac>` when `secret` is configured
- Exponential backoff retry on non-2xx responses

Supported fields per provider entry: `name`, `api_key` (literal, not
recommended), `api_key_env` (env var name holding the key), `models_url`,
`prefix`, `provider` (`custom_llm_provider` match), `api_base` (optional exact
`api_base` match), `currency` (default `USD`), `price_unit` (`token` or `1m`,
default `token`), `input_field`, `output_field`, `cache_read_field`,
`cache_write_field`, `context_field`. Environment variable placeholders
`${VAR}` are expanded in every string field. `prefix` is optional and only
needed when LiteLLM model names carry the provider prefix; matching also
falls back to `litellm_params.model`. `price_unit` is honored per provider;
an explicitly passed `--price-unit` overrides all providers.

### Configure model parameters

```bash
# Set max_tokens (and max_output_tokens) and max_input_tokens for selected models
litellm-mux models -f "provider:gemini" config --max-tokens 4096

# Set only max_input_tokens
litellm-mux models -f "provider:gemini" config --max-input-tokens 128000
```

### Check models

Verify that models are present on the LiteLLM proxy and not disabled/blocked:

```bash
# Check configuration state of all models (default)
litellm-mux models check

# Check specific models by name or ID
litellm-mux models check gpt-4o claude-3

# Check models matching a filter (negation supported with !)
litellm-mux models -f "provider:gemini" models check
litellm-mux models -f "provider:!gemini" models check

# End-to-end online check: send a minimal completion request per model
litellm-mux models check --online --timeout 30 --verbose

# The request endpoint follows the model mode: chat models are checked via
# /chat/completions, embedding models via /embeddings
litellm-mux models check -f "mode:embedding" --online

# Check and automatically tag/block unreachable models on the LiteLLM proxy
litellm-mux models check --online --tag-on-failure --tag-name unreachable --tag-name-not-found "not found" --block-on "not_found"

# Check online without blocking anything, only tagging
litellm-mux models check --online --tag-on-failure --no-block

# Machine-readable output (deprecated, use --output json)
litellm-mux models check --json --online

# JSON output (recommended)
litellm-mux models check --output json

# Send results to webhook
litellm-mux models check --output json --webhook-url https://n8n.example/webhook/litellm-mux
```

The JSON output includes a summary and per-model results:
```json
{
  "version": "0.5.1",
  "timestamp": "2026-12-18T13:34:19Z",
  "mode": "configured",
  "summary": { "total": 104, "reachable": 104, "unreachable": 0 },
  "results": [
    {
      "model_name": "gpt-oss-20b-ovhcloud",
      "model_id": "acb6ec9b-896e-46be-b588-6a5e0fa41261",
      "provider": "ovhcloud",
      "credential": "OVHcloud",
      "reachable": true,
      "disabled": false
    }
  ]
}
```

Flags for `models check`: `--online`, `--timeout` (default 15s), `--tag-on-failure`, `--tag-name` (default `unreachable`), `--tag-name-not-found` (default `not found`), `--block-on` (default `not_found`), `--no-block`, `-v/--verbose`, `--json` (deprecated), `--output` (`text` or `json`), `--webhook-url`.

### Copy / multiplex models

```bash
# Preview the copy plan (dry-run)
litellm-mux models copy -n "source-model" "new-name"

# Copy to a specific target credential
litellm-mux models copy "source-model" "new-name" --credential "Provider Credential B"

# Fan out across all other credentials of the target provider
litellm-mux models copy "source-model" --all-other-credentials

# Fan out with same name across all other credentials (enables LiteLLM load balancing / failover)
litellm-mux models copy "source-model" --all-other-credentials --same-name

# Filter by provider and credential before copying / fanning out
litellm-mux models -f "provider:anthropic" -f "credential:Team Key A" copy "model-v1" --all-other-credentials --same-name --dry-run
```

## Project structure

```text
cmd/litellm-mux/main.go   # Entry point
cmd/root.go               # Root command, persistent flags (--url, --master-key)
cmd/models.go             # `models` command group, shared model selection (-f filters)
cmd/models_ls.go          # `models ls`
cmd/models_rm.go          # `models rm`
cmd/models_copy.go        # `models copy`
cmd/models_tag.go         # `models tags ls/add/rm`
cmd/models_guardrails.go  # `models guardrails ls/add/rm`
cmd/models_enable.go      # `models enable / disable`
cmd/models_check.go        # `models check`
cmd/models_costs.go       # `models costs set`
internal/config/          # Config resolution (flags > env > .env)
internal/client/          # LiteLLM API client (Bearer auth)
internal/models/          # API response types
internal/filter/          # Reusable regex filter engine
```

## License

MIT
