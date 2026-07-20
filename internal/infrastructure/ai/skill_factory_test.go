package ai

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"drawpilot/internal/domain/agent/model"
)

func TestSkillFactoryExposesCatalogToolsInsteadOfFilenameTool(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "battle-plan")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatalf("MkdirAll() error = %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte("---\nname: battle-plan\ndescription: plan skill\n---\nUse a plan."), 0o600); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}

	tools, err := NewSkillFactory().BuildTools(context.Background(), model.ToolSkillsConfig{Type: "directory", Path: root})
	if err != nil {
		t.Fatalf("BuildTools() error = %v", err)
	}
	if len(tools) != 2 {
		t.Fatalf("tool count = %d, want 2 catalog tools", len(tools))
	}
	if got := []string{tools[0].Name(), tools[1].Name()}; strings.Join(got, ",") != "skills.list,skills.load" {
		t.Fatalf("tool names = %#v, want skills.list and skills.load", got)
	}

	router := NewMCPToolRouter()
	for _, tool := range tools {
		router.Register(tool)
	}
	listed, err := router.CallTool(context.Background(), "skills.list", "{}")
	if err != nil || !strings.Contains(listed, "battle-plan") {
		t.Fatalf("skills.list = %q, %v", listed, err)
	}
	loaded, err := router.CallTool(context.Background(), "skills.load", `{"id":"battle-plan"}`)
	if err != nil || !strings.Contains(loaded, "Use a plan.") {
		t.Fatalf("skills.load = %q, %v", loaded, err)
	}
	_, err = router.CallTool(context.Background(), "skill_battle-plan", "{}")
	if err == nil || !strings.Contains(err.Error(), "skills.list") {
		t.Fatalf("direct filename tool error = %v, want skills.list guidance", err)
	}
}
