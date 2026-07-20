// Package skill loads local SKILL.md resources into immutable invocation
// snapshots. A skill is data and instructions, not an automatically callable
// model tool.
package skill

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"gopkg.in/yaml.v3"
)

type Skill struct {
	ID          string
	Name        string
	Description string
	Body        string
	Path        string
}

type Summary struct {
	ID          string
	Name        string
	Description string
}

// Snapshot is immutable by construction: its map is private and Load/List
// return values, never pointers into the registry.
type Snapshot struct {
	Generation uint64
	skills     map[string]Skill
}

func (s Snapshot) Load(id string) (Skill, bool) {
	skill, ok := s.skills[strings.TrimSpace(id)]
	return skill, ok
}

func (s Snapshot) List() []Summary {
	ids := make([]string, 0, len(s.skills))
	for id := range s.skills {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	result := make([]Summary, 0, len(ids))
	for _, id := range ids {
		skill := s.skills[id]
		result = append(result, Summary{ID: skill.ID, Name: skill.Name, Description: skill.Description})
	}
	return result
}

type Registry struct {
	mu         sync.RWMutex
	roots      []string
	generation uint64
	snapshot   Snapshot
}

func NewRegistry(roots ...string) *Registry {
	cleaned := make([]string, 0, len(roots))
	for _, root := range roots {
		if root = strings.TrimSpace(root); root != "" {
			cleaned = append(cleaned, filepath.Clean(root))
		}
	}
	return &Registry{roots: cleaned, snapshot: Snapshot{skills: map[string]Skill{}}}
}

func (r *Registry) Reload() (Snapshot, error) {
	if r == nil {
		return Snapshot{}, fmt.Errorf("skill registry is required")
	}
	skills, err := loadSkills(r.roots)
	if err != nil {
		return Snapshot{}, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.generation++
	r.snapshot = Snapshot{Generation: r.generation, skills: copySkills(skills)}
	return copySnapshot(r.snapshot), nil
}

func (r *Registry) Snapshot() Snapshot {
	if r == nil {
		return Snapshot{skills: map[string]Skill{}}
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	return copySnapshot(r.snapshot)
}

func loadSkills(roots []string) (map[string]Skill, error) {
	skills := make(map[string]Skill)
	for _, root := range roots {
		manifests, err := findManifests(root)
		if err != nil {
			return nil, err
		}
		for _, manifest := range manifests {
			skill, err := loadSkill(manifest)
			if err != nil {
				return nil, err
			}
			if _, exists := skills[skill.ID]; exists {
				return nil, fmt.Errorf("duplicate skill name %q", skill.ID)
			}
			skills[skill.ID] = skill
		}
	}
	return skills, nil
}

func findManifests(root string) ([]string, error) {
	info, err := os.Stat(root)
	if err != nil {
		return nil, fmt.Errorf("inspect skill root %q: %w", root, err)
	}
	if !info.IsDir() {
		if filepath.Base(root) != "SKILL.md" {
			return nil, fmt.Errorf("skill resource %q is not SKILL.md", root)
		}
		return []string{root}, nil
	}
	var manifests []string
	err = filepath.WalkDir(root, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if !entry.IsDir() && entry.Name() == "SKILL.md" {
			manifests = append(manifests, path)
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("scan skill root %q: %w", root, err)
	}
	sort.Strings(manifests)
	return manifests, nil
}

func loadSkill(path string) (Skill, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Skill{}, fmt.Errorf("read skill %q: %w", path, err)
	}
	metadata, body, err := splitFrontMatter(string(data))
	if err != nil {
		return Skill{}, fmt.Errorf("parse skill %q: %w", path, err)
	}
	name := strings.TrimSpace(metadata.Name)
	if name == "" {
		return Skill{}, fmt.Errorf("parse skill %q: front matter name is required", path)
	}
	return Skill{ID: name, Name: name, Description: strings.TrimSpace(metadata.Description), Body: body, Path: path}, nil
}

type skillMetadata struct {
	Name        string `yaml:"name"`
	Description string `yaml:"description"`
}

func splitFrontMatter(content string) (skillMetadata, string, error) {
	if !strings.HasPrefix(content, "---\n") {
		return skillMetadata{}, "", fmt.Errorf("front matter must start with ---")
	}
	rest := strings.TrimPrefix(content, "---\n")
	end := strings.Index(rest, "\n---\n")
	if end < 0 {
		return skillMetadata{}, "", fmt.Errorf("front matter terminator is required")
	}
	var metadata skillMetadata
	if err := yaml.Unmarshal([]byte(rest[:end]), &metadata); err != nil {
		return skillMetadata{}, "", err
	}
	return metadata, rest[end+len("\n---\n"):], nil
}

func copySnapshot(snapshot Snapshot) Snapshot {
	return Snapshot{Generation: snapshot.Generation, skills: copySkills(snapshot.skills)}
}

func copySkills(skills map[string]Skill) map[string]Skill {
	result := make(map[string]Skill, len(skills))
	for id, skill := range skills {
		result[id] = skill
	}
	return result
}
