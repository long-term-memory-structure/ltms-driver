package llm

import "fmt"

// NewProvider builds a provider client by registry name. Adding a provider is
// three steps: a file implementing Provider, a case here, and rows in models.json.
func NewProvider(name, apiKey string) (Provider, error) {
	if apiKey == "" {
		return nil, fmt.Errorf("no API key for provider %q", name)
	}
	switch name {
	case "anthropic":
		return NewAnthropic(apiKey), nil
	case "deepseek":
		return NewDeepSeek(apiKey), nil
	case "xai":
		return NewXAI(apiKey), nil
	case "gemini":
		return NewGemini(apiKey), nil
	default:
		return nil, fmt.Errorf("unknown provider %q (have: anthropic, deepseek, xai, gemini)", name)
	}
}
