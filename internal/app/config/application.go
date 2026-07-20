package config

import (
	"encoding/base64"
	"fmt"
	"os"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

type Application struct {
	App      AppSection      `yaml:"app"`
	Server   ServerSection   `yaml:"server"`
	Database DatabaseSection `yaml:"database"`
	Redis    RedisSection    `yaml:"redis"`
	Tools    ToolsSection    `yaml:"tools"`
	Policy   PolicySection   `yaml:"policy"`
	Agent    AgentSection    `yaml:"agent"`
	LLM      LLMSection      `yaml:"llm"`
	Auth     AuthSection     `yaml:"auth"`
	RAG      RAGSection      `yaml:"rag"`
}

type AppSection struct {
	Name string `yaml:"name"`
	Env  string `yaml:"env"`
}

type ServerSection struct {
	Addr string `yaml:"addr"`
}

type DatabaseSection struct {
	Required bool   `yaml:"required"`
	DSN      string `yaml:"dsn"`
}

type RedisSection struct {
	Required bool   `yaml:"required"`
	Addr     string `yaml:"addr"`
	Password string `yaml:"password"`
	DB       int    `yaml:"db"`
}

type ToolsSection struct {
	BaiduSearch RemoteMCPSection `yaml:"baidu-search"`
}

type PolicySection struct {
	SensitiveTermsRaw string `yaml:"sensitive-terms"`
}

func (s PolicySection) SensitiveTerms() []string {
	parts := strings.Split(s.SensitiveTermsRaw, ",")
	result := make([]string, 0, len(parts))
	seen := make(map[string]struct{}, len(parts))
	for _, part := range parts {
		term := strings.ToLower(strings.TrimSpace(part))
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

// RemoteMCPSection is intentionally explicit: no remote MCP service is
// contacted unless enabled is true and its endpoint/allow-list are supplied.
type RemoteMCPSection struct {
	Enabled        bool     `yaml:"enabled"`
	BaseURI        string   `yaml:"base-uri"`
	SSEEndpoint    string   `yaml:"sse-endpoint"`
	RequestTimeout int      `yaml:"request-timeout"`
	AllowedTools   []string `yaml:"allowed-tools"`
}

type AgentSection struct {
	ConfigPaths []string `yaml:"config-paths"`
	Runtime     string   `yaml:"runtime"`
}

const (
	AgentRuntimeLegacy = "legacy"
	AgentRuntimeADKv2  = "adk-v2"
)

func (s AgentSection) RuntimeMode() (string, error) {
	runtime := strings.ToLower(strings.TrimSpace(s.Runtime))
	if runtime == "" {
		return AgentRuntimeADKv2, nil
	}
	switch runtime {
	case AgentRuntimeLegacy, AgentRuntimeADKv2:
		return runtime, nil
	default:
		return "", fmt.Errorf("agent.runtime must be %q or %q, got %q", AgentRuntimeLegacy, AgentRuntimeADKv2, s.Runtime)
	}
}

type LLMSection struct {
	RequestTimeout string `yaml:"request-timeout"`
}

type AuthSection struct {
	Enabled           bool   `yaml:"enabled"`
	Issuer            string `yaml:"issuer"`
	Audience          string `yaml:"audience"`
	Ed25519PrivateKey string `yaml:"ed25519-private-key"`
	Ed25519PublicKey  string `yaml:"ed25519-public-key"`
	AccessTTL         string `yaml:"access-ttl"`
	RefreshTTL        string `yaml:"refresh-ttl"`
	CookieSecure      bool   `yaml:"cookie-secure"`
}

type RAGSection struct {
	Enabled         bool                  `yaml:"enabled"`
	ConsentRequired bool                  `yaml:"consent-required"`
	MinIO           MinIOSection          `yaml:"minio"`
	Qdrant          QdrantSection         `yaml:"qdrant"`
	Embedding       RemoteEmbeddingConfig `yaml:"embedding"`
	Reranker        RemoteRerankerConfig  `yaml:"reranker"`
	Chunking        RAGChunkingSection    `yaml:"chunking"`
}

type MinIOSection struct {
	Endpoint  string `yaml:"endpoint"`
	AccessKey string `yaml:"access-key"`
	SecretKey string `yaml:"secret-key"`
	Bucket    string `yaml:"bucket"`
	UseSSL    bool   `yaml:"use-ssl"`
}

type QdrantSection struct {
	Endpoint   string `yaml:"endpoint"`
	APIKey     string `yaml:"api-key"`
	Collection string `yaml:"collection"`
	Dimension  int    `yaml:"dimension"`
}

type RemoteEmbeddingConfig struct {
	BaseURL string `yaml:"base-url"`
	APIKey  string `yaml:"api-key"`
	Model   string `yaml:"model"`
}

type RemoteRerankerConfig struct {
	BaseURL string `yaml:"base-url"`
	APIKey  string `yaml:"api-key"`
	Model   string `yaml:"model"`
}

type RAGChunkingSection struct {
	ChildMinChars     int `yaml:"child-min-chars"`
	ChildMaxChars     int `yaml:"child-max-chars"`
	OverlapChars      int `yaml:"overlap-chars"`
	ParentMaxChars    int `yaml:"parent-max-chars"`
	DenseCandidates   int `yaml:"dense-candidates"`
	LexicalCandidates int `yaml:"lexical-candidates"`
	RRFLimit          int `yaml:"rrf-limit"`
	RerankLimit       int `yaml:"rerank-limit"`
}

const (
	defaultAuthAccessTTL  = 15 * time.Minute
	defaultAuthRefreshTTL = 14 * 24 * time.Hour
)

func (s AuthSection) AccessTTLDuration() (time.Duration, error) {
	return parsePositiveDuration("auth.access-ttl", s.AccessTTL, defaultAuthAccessTTL)
}

func (s AuthSection) RefreshTTLDuration() (time.Duration, error) {
	return parsePositiveDuration("auth.refresh-ttl", s.RefreshTTL, defaultAuthRefreshTTL)
}

const defaultLLMRequestTimeout = 5 * time.Minute

func (s LLMSection) RequestTimeoutDuration() (time.Duration, error) {
	return parsePositiveDuration("llm.request-timeout", s.RequestTimeout, defaultLLMRequestTimeout)
}

func parsePositiveDuration(name, raw string, fallback time.Duration) (time.Duration, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return fallback, nil
	}
	d, err := time.ParseDuration(raw)
	if err != nil {
		return 0, fmt.Errorf("invalid %s %q: %w", name, raw, err)
	}
	if d <= 0 {
		return 0, fmt.Errorf("%s must be positive, got %q", name, raw)
	}
	return d, nil
}

func LoadApplication(path string) (Application, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Application{}, fmt.Errorf("read application config %s: %w", path, err)
	}
	var app Application
	expanded := expandEnvPlaceholders(string(data))
	if err := yaml.Unmarshal([]byte(expanded), &app); err != nil {
		return Application{}, fmt.Errorf("parse application config: %w", err)
	}
	if app.Server.Addr == "" {
		app.Server.Addr = ":8091"
	}
	if app.App.Env == "" {
		app.App.Env = "local"
	}
	if _, err := app.LLM.RequestTimeoutDuration(); err != nil {
		return Application{}, err
	}
	if _, err := app.Agent.RuntimeMode(); err != nil {
		return Application{}, err
	}
	if err := validateRemoteMCP("baidu-search", &app.Tools.BaiduSearch); err != nil {
		return Application{}, err
	}
	if err := validateAuth(app.App.Env, app.Auth); err != nil {
		return Application{}, err
	}
	if app.RAG.Enabled && !app.Auth.Enabled {
		return Application{}, fmt.Errorf("auth.enabled must be true when rag.enabled is true")
	}
	if err := validateRAG(app.RAG); err != nil {
		return Application{}, err
	}
	return app, nil
}

func validateRAG(rag RAGSection) error {
	if !rag.Enabled {
		return nil
	}
	if !rag.ConsentRequired {
		return fmt.Errorf("rag.consent-required must be true when enabled")
	}
	if strings.TrimSpace(rag.MinIO.Endpoint) == "" || strings.TrimSpace(rag.MinIO.AccessKey) == "" || strings.TrimSpace(rag.MinIO.SecretKey) == "" || strings.TrimSpace(rag.MinIO.Bucket) == "" {
		return fmt.Errorf("rag.minio.endpoint, access-key, secret-key and bucket are required when enabled")
	}
	if strings.TrimSpace(rag.Qdrant.Endpoint) == "" || strings.TrimSpace(rag.Qdrant.Collection) == "" || rag.Qdrant.Dimension <= 0 {
		return fmt.Errorf("rag.qdrant.endpoint, collection and positive dimension are required when enabled")
	}
	if err := validateRemoteModel("rag.embedding", rag.Embedding.BaseURL, rag.Embedding.APIKey, rag.Embedding.Model); err != nil {
		return err
	}
	if err := validateRemoteModel("rag.reranker", rag.Reranker.BaseURL, rag.Reranker.APIKey, rag.Reranker.Model); err != nil {
		return err
	}
	chunking := rag.Chunking
	if chunking.ChildMinChars < 300 || chunking.ChildMaxChars < chunking.ChildMinChars || chunking.ChildMaxChars > 500 || chunking.OverlapChars != 60 || chunking.ParentMaxChars < 900 || chunking.ParentMaxChars > 1200 || chunking.DenseCandidates != 40 || chunking.LexicalCandidates != 40 || chunking.RRFLimit != 30 || chunking.RerankLimit != 6 {
		return fmt.Errorf("rag.chunking must use child 300-500, overlap 60, parent 900-1200, dense/lexical 40, rrf 30 and rerank 6")
	}
	return nil
}

func validateRemoteModel(prefix, baseURL, apiKey, model string) error {
	if strings.TrimSpace(baseURL) == "" || strings.TrimSpace(apiKey) == "" || strings.TrimSpace(model) == "" {
		return fmt.Errorf("%s.base-url, api-key and model are required when enabled", prefix)
	}
	return nil
}

func validateAuth(environment string, auth AuthSection) error {
	if strings.EqualFold(strings.TrimSpace(environment), "production") && !auth.Enabled {
		return fmt.Errorf("auth.enabled must be true in production")
	}
	if !auth.Enabled {
		return nil
	}
	if strings.TrimSpace(auth.Issuer) == "" {
		return fmt.Errorf("auth.issuer is required when enabled")
	}
	if strings.TrimSpace(auth.Audience) == "" {
		return fmt.Errorf("auth.audience is required when enabled")
	}
	privateKey, err := base64.StdEncoding.DecodeString(strings.TrimSpace(auth.Ed25519PrivateKey))
	if err != nil || len(privateKey) != 64 {
		return fmt.Errorf("auth.ed25519-private-key must be a base64 raw Ed25519 private key")
	}
	publicKey, err := base64.StdEncoding.DecodeString(strings.TrimSpace(auth.Ed25519PublicKey))
	if err != nil || len(publicKey) != 32 {
		return fmt.Errorf("auth.ed25519-public-key must be a base64 raw Ed25519 public key")
	}
	if _, err := auth.AccessTTLDuration(); err != nil {
		return err
	}
	if _, err := auth.RefreshTTLDuration(); err != nil {
		return err
	}
	return nil
}

func validateRemoteMCP(name string, config *RemoteMCPSection) error {
	if config == nil || !config.Enabled {
		return nil
	}
	if strings.TrimSpace(config.BaseURI) == "" {
		return fmt.Errorf("tools.%s.base-uri is required when enabled", name)
	}
	if config.RequestTimeout <= 0 {
		config.RequestTimeout = 30_000
	}
	if len(config.AllowedTools) == 0 {
		return fmt.Errorf("tools.%s.allowed-tools is required when enabled", name)
	}
	for _, tool := range config.AllowedTools {
		if strings.TrimSpace(tool) == "" {
			return fmt.Errorf("tools.%s.allowed-tools cannot contain an empty name", name)
		}
	}
	return nil
}
