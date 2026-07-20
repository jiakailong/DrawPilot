package config

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestLoadApplicationExpandsEnvironment(t *testing.T) {
	t.Setenv("APP_ENV", "test")
	t.Setenv("SERVER_ADDR", ":19091")
	t.Setenv("MYSQL_REQUIRED", "true")
	t.Setenv("REDIS_DB", "4")

	path := filepath.Join(t.TempDir(), "application.yaml")
	data := []byte(`
app:
  name: DrawPilot
  env: "${APP_ENV:-local}"
server:
  addr: "${SERVER_ADDR:-:8091}"
database:
  required: ${MYSQL_REQUIRED:-false}
  dsn: "${MYSQL_DSN:-drawpilot:drawpilot@tcp(localhost:13306)/drawpilot}"
redis:
  required: ${REDIS_REQUIRED:-false}
  addr: "${REDIS_ADDR:-localhost:16379}"
  password: "${REDIS_PASSWORD:-}"
  db: ${REDIS_DB:-0}
llm:
  request-timeout: 30s
`)
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}

	app, err := LoadApplication(path)
	if err != nil {
		t.Fatalf("LoadApplication() error = %v", err)
	}
	if app.App.Env != "test" {
		t.Errorf("App.Env = %q, want test", app.App.Env)
	}
	if app.Server.Addr != ":19091" {
		t.Errorf("Server.Addr = %q, want :19091", app.Server.Addr)
	}
	if !app.Database.Required {
		t.Error("Database.Required = false, want true")
	}
	if app.Database.DSN != "drawpilot:drawpilot@tcp(localhost:13306)/drawpilot" {
		t.Errorf("Database.DSN = %q", app.Database.DSN)
	}
	if app.Redis.DB != 4 {
		t.Errorf("Redis.DB = %d, want 4", app.Redis.DB)
	}
}

func TestLoadApplicationRejectsEnabledBaiduSearchWithoutEndpoint(t *testing.T) {
	path := filepath.Join(t.TempDir(), "application.yaml")
	data := []byte(`
app: {name: DrawPilot, env: test}
server: {addr: ":19091"}
tools:
  baidu-search:
    enabled: true
    allowed-tools: [web_search]
`)
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
	_, err := LoadApplication(path)
	if err == nil || !strings.Contains(err.Error(), "baidu-search.base-uri") {
		t.Fatalf("LoadApplication() error = %v, want baidu-search.base-uri validation", err)
	}
}

func TestLoadApplicationParsesSensitiveTerms(t *testing.T) {
	path := filepath.Join(t.TempDir(), "application.yaml")
	data := []byte(`
app: {name: DrawPilot, env: test}
policy:
  sensitive-terms: "internal-secret, token , internal-secret"
`)
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
	app, err := LoadApplication(path)
	if err != nil {
		t.Fatalf("LoadApplication() error = %v", err)
	}
	if got := app.Policy.SensitiveTerms(); !reflect.DeepEqual(got, []string{"internal-secret", "token"}) {
		t.Fatalf("SensitiveTerms() = %#v", got)
	}
}

func TestLoadApplicationRejectsEnabledAuthWithMissingEd25519Keys(t *testing.T) {
	path := filepath.Join(t.TempDir(), "application.yaml")
	data := []byte(`
app: {name: DrawPilot, env: test}
auth:
  enabled: true
  issuer: drawpilot
  audience: drawpilot-api
`)
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}

	_, err := LoadApplication(path)
	if err == nil || !strings.Contains(err.Error(), "auth.ed25519") {
		t.Fatalf("LoadApplication() error = %v, want auth.ed25519 validation", err)
	}
}

func TestLoadApplicationRejectsEnabledRAGWithMissingStorageConfiguration(t *testing.T) {
	path := filepath.Join(t.TempDir(), "application.yaml")
	data := []byte(`
app: {name: DrawPilot, env: test}
auth:
  enabled: true
  issuer: drawpilot
  audience: drawpilot-api
  ed25519-private-key: AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA==
  ed25519-public-key: AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=
rag:
  enabled: true
  consent-required: true
`)
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}

	_, err := LoadApplication(path)
	if err == nil || !strings.Contains(err.Error(), "rag.minio") {
		t.Fatalf("LoadApplication() error = %v, want rag.minio validation", err)
	}
}

func TestLoadApplicationRejectsEnabledRAGWithoutAuthentication(t *testing.T) {
	path := filepath.Join(t.TempDir(), "application.yaml")
	data := []byte(`
app: {name: DrawPilot, env: test}
rag:
  enabled: true
  consent-required: true
  minio: {endpoint: minio:9000, access-key: minio, secret-key: miniosecret, bucket: knowledge}
  qdrant: {endpoint: http://qdrant:6333, collection: knowledge, dimension: 1024}
  embedding: {base-url: https://embedding.example, api-key: secret, model: BAAI/bge-m3}
  reranker: {base-url: https://reranker.example, api-key: secret, model: BAAI/bge-reranker-v2-m3}
  chunking: {child-min-chars: 300, child-max-chars: 500, overlap-chars: 60, parent-max-chars: 1000, dense-candidates: 40, lexical-candidates: 40, rrf-limit: 30, rerank-limit: 6}
`)
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}

	_, err := LoadApplication(path)
	if err == nil || !strings.Contains(err.Error(), "auth.enabled") {
		t.Fatalf("LoadApplication() error = %v, want auth.enabled validation", err)
	}
}
