package workflow

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
	"sync"
)

// Definition is a versioned, framework-independent workflow publication.
// Root is deliberately a Node instead of an ADK type so stored configuration
// remains stable when the runtime adapter changes.
type Definition struct {
	ID      string
	Version string
	Digest  string
	Root    Node
}

// Snapshot is the immutable workflow view assigned to an invocation. It is
// returned by value so callers cannot alter registry-owned metadata.
type Snapshot struct {
	Definition Definition
}

// Registry retains published definitions by ID and version. It has no reload
// mutation operation: publication is append-only and callers choose a version
// explicitly, which pins in-flight runs to their original rule tree.
type Registry struct {
	mu          sync.RWMutex
	definitions map[string]Snapshot
}

func NewRegistry() *Registry {
	return &Registry{definitions: make(map[string]Snapshot)}
}

// NewDefinition validates the metadata that can be checked before a registry
// exists and gives the configuration loader a stable digest to publish.
func NewDefinition(id, version string, root Node) (Definition, error) {
	definition := Definition{ID: id, Version: version, Root: root}
	if err := validateDefinition(definition); err != nil {
		return Definition{}, err
	}
	definition.Digest = definitionDigest(definition)
	return definition, nil
}

func (r *Registry) Publish(definition Definition) (Snapshot, error) {
	if r == nil {
		return Snapshot{}, fmt.Errorf("workflow registry is required")
	}
	if err := validateDefinition(definition); err != nil {
		return Snapshot{}, err
	}
	definition = copyDefinition(definition)
	if definition.Digest == "" {
		definition.Digest = definitionDigest(definition)
	}
	key := definitionKey(definition.ID, definition.Version)

	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.definitions[key]; exists {
		return Snapshot{}, fmt.Errorf("workflow %q version %q is already published", definition.ID, definition.Version)
	}
	snapshot := Snapshot{Definition: definition}
	r.definitions[key] = snapshot
	return copySnapshot(snapshot), nil
}

func (r *Registry) Resolve(id, version string) (Snapshot, bool) {
	if r == nil {
		return Snapshot{}, false
	}
	r.mu.RLock()
	snapshot, ok := r.definitions[definitionKey(id, version)]
	r.mu.RUnlock()
	if !ok {
		return Snapshot{}, false
	}
	return copySnapshot(snapshot), true
}

func validateDefinition(definition Definition) error {
	if strings.TrimSpace(definition.ID) == "" {
		return fmt.Errorf("workflow definition id is required")
	}
	if strings.TrimSpace(definition.Version) == "" {
		return fmt.Errorf("workflow definition %q version is required", definition.ID)
	}
	if definition.Root == nil {
		return fmt.Errorf("workflow definition %q root is required", definition.ID)
	}
	if strings.TrimSpace(definition.Root.ID()) == "" {
		return fmt.Errorf("workflow definition %q root id is required", definition.ID)
	}
	return nil
}

func definitionKey(id, version string) string {
	return strings.TrimSpace(id) + ":" + strings.TrimSpace(version)
}

func definitionDigest(definition Definition) string {
	sum := sha256.Sum256([]byte(definitionKey(definition.ID, definition.Version) + ":" + nodeFingerprint(definition.Root)))
	return hex.EncodeToString(sum[:])
}

func nodeFingerprint(node Node) string {
	switch typed := node.(type) {
	case sequentialNode:
		return "sequential(" + typed.id + ":" + childFingerprints(typed.children) + ")"
	case parallelNode:
		return "parallel(" + typed.id + ":" + childFingerprints(typed.children) + ")"
	case loopNode:
		return fmt.Sprintf("loop(%s:%d:%s)", typed.id, typed.maxIterations, nodeFingerprint(typed.body))
	case conditionNode:
		return "condition(" + typed.id + ":" + typed.stateKey + ":" + typed.expected + ":" + nodeFingerprint(typed.thenNode) + ":" + nodeFingerprint(typed.elseNode) + ")"
	case referenceNode:
		return "reference(" + string(typed.kind) + ":" + typed.id + ":" + typed.reference + ")"
	case leafNode:
		return "leaf(" + typed.id + ")"
	case nil:
		return "nil"
	default:
		return fmt.Sprintf("node(%T:%s)", node, node.ID())
	}
}

func childFingerprints(children []Node) string {
	parts := make([]string, len(children))
	for index, child := range children {
		parts[index] = nodeFingerprint(child)
	}
	return strings.Join(parts, ",")
}

func copyDefinition(definition Definition) Definition {
	return Definition{
		ID:      definition.ID,
		Version: definition.Version,
		Digest:  definition.Digest,
		Root:    definition.Root,
	}
}

func copySnapshot(snapshot Snapshot) Snapshot {
	return Snapshot{Definition: copyDefinition(snapshot.Definition)}
}
