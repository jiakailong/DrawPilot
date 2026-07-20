package skill

import (
	"os"
	"path/filepath"
	"testing"
)

func TestReloadDoesNotChangeExistingInvocationSnapshot(t *testing.T) {
	root := t.TempDir()
	writeSkill(t, root, "diagram", "first version")
	registry := NewRegistry(root)

	first, err := registry.Reload()
	if err != nil {
		t.Fatalf("first Reload() error = %v", err)
	}
	writeSkill(t, root, "diagram", "second version")
	second, err := registry.Reload()
	if err != nil {
		t.Fatalf("second Reload() error = %v", err)
	}

	oldSkill, ok := first.Load("diagram")
	if !ok {
		t.Fatal("first snapshot did not contain skill")
	}
	currentSkill, ok := second.Load("diagram")
	if !ok {
		t.Fatal("second snapshot did not contain skill")
	}
	if oldSkill.Body == currentSkill.Body {
		t.Fatalf("old and current body = %q, want distinct immutable snapshots", oldSkill.Body)
	}
	if first.Generation >= second.Generation {
		t.Fatalf("generations = %d then %d, want increasing", first.Generation, second.Generation)
	}
}

func TestReloadRejectsDuplicateSkillNames(t *testing.T) {
	root := t.TempDir()
	writeSkill(t, root, "one", "first")
	writeSkill(t, root, "two", "second")
	for _, directory := range []string{"one", "two"} {
		path := filepath.Join(root, directory, "SKILL.md")
		data := []byte("---\nname: duplicate\ndescription: duplicate\n---\nbody")
		if err := os.WriteFile(path, data, 0o600); err != nil {
			t.Fatalf("WriteFile(%q) error = %v", path, err)
		}
	}
	_, err := NewRegistry(root).Reload()
	if err == nil {
		t.Fatal("Reload() error = nil, want duplicate name error")
	}
}

func writeSkill(t *testing.T, root, id, body string) {
	t.Helper()
	dir := filepath.Join(root, id)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatalf("MkdirAll() error = %v", err)
	}
	data := []byte("---\nname: " + id + "\ndescription: test skill\n---\n" + body)
	if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), data, 0o600); err != nil {
		t.Fatalf("WriteFile() error = %v", err)
	}
}
