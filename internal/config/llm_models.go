package config

import "strings"

// LLM model catalog, derived from the provider configuration in .env. The
// governance "approved models" allow-list is chosen from this catalog rather than
// typed by hand, so an admin can only approve models reachable through a provider
// that is actually configured (its API key is present). The curated per-provider
// lists are the models the AI service's provider adapters support; the active
// LLM_MODEL is always surfaced under its provider even if the curated list has
// not caught up yet.

// LLMProviderInfo describes one LLM provider and the models it offers.
type LLMProviderInfo struct {
	ID         string   `json:"id"`         // anthropic | google | openai
	Label      string   `json:"label"`      // human-readable provider name
	Configured bool     `json:"configured"` // an API key for it is present in .env
	Active     bool     `json:"active"`     // the provider currently selected (LLM_PROVIDER)
	Models     []string `json:"models"`     // model ids selectable for this provider
}

// LLMCatalog is the full provider/model picture served to the admin UI.
type LLMCatalog struct {
	ActiveProvider string            `json:"active_provider"`
	ActiveModel    string            `json:"active_model"`
	Providers      []LLMProviderInfo `json:"providers"`
}

type providerSpec struct {
	id     string
	label  string
	keyFn  func(Config) string
	models []string
}

// providerCatalog is the curated set of providers and their models. Keep model
// ids in sync with the AI service's provider adapters (apps/ai/app/providers).
var providerCatalog = []providerSpec{
	{
		id:     "anthropic",
		label:  "Anthropic (Claude)",
		keyFn:  func(c Config) string { return c.AnthropicAPIKey },
		models: []string{"claude-opus-5-6", "claude-sonnet-5-6", "claude-haiku-5-5", "claude-fable-5-2", "claude-opus-4-8"},
	},
	{
		id:     "google",
		label:  "Google (Gemini)",
		keyFn:  func(c Config) string { return c.GeminiAPIKey },
		models: []string{"gemini-3.8-pro", "gemini-3.8-flash", "gemini-2.5-pro", "gemini-2.5-flash"},
	},
	{
		id:     "openai",
		label:  "OpenAI (GPT)",
		keyFn:  func(c Config) string { return c.OpenAIAPIKey },
		models: []string{"gpt-4o", "gpt-4o-mini", "gpt-4.1", "o3"},
	},
}

// normalizeProvider maps aliases to canonical provider ids ("gemini" → "google").
func normalizeProvider(p string) string {
	switch strings.ToLower(strings.TrimSpace(p)) {
	case "gemini":
		return "google"
	default:
		return strings.ToLower(strings.TrimSpace(p))
	}
}

// LLMCatalog builds the provider/model catalog from the current configuration.
func (c Config) LLMCatalog() LLMCatalog {
	active := normalizeProvider(c.LLMProvider)
	out := LLMCatalog{ActiveProvider: active, ActiveModel: c.LLMModel}
	for _, p := range providerCatalog {
		models := append([]string(nil), p.models...)
		// Surface the active model even if the curated list does not list it yet.
		if p.id == active && c.LLMModel != "" && !containsStr(models, c.LLMModel) {
			models = append([]string{c.LLMModel}, models...)
		}
		out.Providers = append(out.Providers, LLMProviderInfo{
			ID:         p.id,
			Label:      p.label,
			Configured: strings.TrimSpace(p.keyFn(c)) != "",
			Active:     p.id == active,
			Models:     models,
		})
	}
	return out
}

func containsStr(xs []string, v string) bool {
	for _, x := range xs {
		if x == v {
			return true
		}
	}
	return false
}
