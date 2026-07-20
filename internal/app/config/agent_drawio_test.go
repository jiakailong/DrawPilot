package config

import (
	"path/filepath"
	"runtime"
	"testing"
)

func TestDrawPilotAgentConfigurationDeclaresLocalSkillCatalog(t *testing.T) {
	t.Setenv("OPENAI_BASE_URL", "https://example.invalid")
	t.Setenv("OPENAI_API_KEY", "test-key")
	t.Setenv("OPENAI_MODEL", "test-model")
	_, thisFile, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("resolve test file path")
	}
	path := filepath.Join(filepath.Dir(thisFile), "../../../configs/agent/agent-draw-io.yaml")
	tables, err := LoadAgentTablesFile(path)
	if err != nil {
		t.Fatalf("LoadAgentTablesFile() error = %v", err)
	}
	table, ok := tables["drawPilot"]
	if !ok {
		t.Fatalf("DrawPilot table is not configured: %#v", tables)
	}
	skills := table.Module.ChatModel.ToolSkillsList
	if len(skills) != 1 || skills[0].Type != "directory" || skills[0].Path != "configs/skills" {
		t.Fatalf("tool-skills-list = %#v, want directory configs/skills", skills)
	}
}
