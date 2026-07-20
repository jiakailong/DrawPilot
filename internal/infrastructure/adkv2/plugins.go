// Package adkv2 contains the production adapters built on Google ADK v2.
package adkv2

import (
	"errors"
	"fmt"
	"strings"

	"go.uber.org/zap"
	adkagent "google.golang.org/adk/v2/agent"
	"google.golang.org/adk/v2/plugin"
	"google.golang.org/genai"
)

// ErrSensitiveContent is returned from the ADK user-message hook before an
// agent or model sees text that matches the configured policy.
var ErrSensitiveContent = errors.New("sensitive content is blocked")

// NewPolicyPlugins creates real Google ADK v2 plugins. They are deliberately
// independent from the legacy runner so a caller can pass them directly to
// runner.Config.PluginConfig.
func NewPolicyPlugins(logger *zap.Logger, sensitiveTerms []string) ([]*plugin.Plugin, error) {
	if logger == nil {
		logger = zap.NewNop()
	}
	terms := normalizeSensitiveTerms(sensitiveTerms)

	audit, err := plugin.New(plugin.Config{
		Name: "audit",
		OnUserMessageCallback: func(_ adkagent.InvocationContext, content *genai.Content) (*genai.Content, error) {
			logger.Info("adk user message accepted", zap.Int("parts", contentParts(content)))
			return content, nil
		},
	})
	if err != nil {
		return nil, fmt.Errorf("create audit plugin: %w", err)
	}

	sensitive, err := plugin.New(plugin.Config{
		Name: "sensitive-word-filter",
		OnUserMessageCallback: func(_ adkagent.InvocationContext, content *genai.Content) (*genai.Content, error) {
			text := strings.ToLower(contentText(content))
			for _, term := range terms {
				if strings.Contains(text, term) {
					logger.Warn("adk user message blocked by sensitive-word policy", zap.String("term", term))
					return nil, fmt.Errorf("%w: matched configured term", ErrSensitiveContent)
				}
			}
			return content, nil
		},
	})
	if err != nil {
		return nil, fmt.Errorf("create sensitive-word plugin: %w", err)
	}
	return []*plugin.Plugin{audit, sensitive}, nil
}

func normalizeSensitiveTerms(terms []string) []string {
	result := make([]string, 0, len(terms))
	seen := make(map[string]struct{}, len(terms))
	for _, raw := range terms {
		term := strings.ToLower(strings.TrimSpace(raw))
		if term == "" {
			continue
		}
		if _, exists := seen[term]; exists {
			continue
		}
		seen[term] = struct{}{}
		result = append(result, term)
	}
	return result
}

func contentText(content *genai.Content) string {
	if content == nil {
		return ""
	}
	var builder strings.Builder
	for _, part := range content.Parts {
		if part != nil {
			builder.WriteString(part.Text)
		}
	}
	return builder.String()
}

func contentParts(content *genai.Content) int {
	if content == nil {
		return 0
	}
	return len(content.Parts)
}
