// Package diagram contains DrawPilot's deterministic DiagramIR and the sole
// renderer that is allowed to create Draw.io XML.
package diagram

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"sort"
	"strings"
)

var (
	ErrInvalidSpec = errors.New("diagram specification is invalid")
	ErrUnknownNode = errors.New("diagram node does not exist")
	ErrUnknownEdge = errors.New("diagram edge does not exist")
	ErrDuplicateID = errors.New("diagram identifier is duplicated")
)

type Node struct {
	ID     string
	Label  string
	X      float64
	Y      float64
	Width  float64
	Height float64
	Style  string
}

type Edge struct {
	ID     string
	Source string
	Target string
	Label  string
	Style  string
}

type DiagramSpec struct {
	Name  string
	Nodes []Node
	Edges []Edge
}

type DiagramPatch struct {
	AddNodes      []Node
	UpdateNodes   []Node
	RemoveNodeIDs []string
	AddEdges      []Edge
	UpdateEdges   []Edge
	RemoveEdgeIDs []string
}

type Engine struct{}

func NewEngine() *Engine { return &Engine{} }

func (Engine) Validate(spec DiagramSpec) error {
	nodeIDs := make(map[string]struct{}, len(spec.Nodes))
	for _, node := range spec.Nodes {
		if strings.TrimSpace(node.ID) == "" {
			return fmt.Errorf("%w: node id is required", ErrInvalidSpec)
		}
		if _, exists := nodeIDs[node.ID]; exists {
			return fmt.Errorf("%w: node %q", ErrDuplicateID, node.ID)
		}
		if node.Width <= 0 || node.Height <= 0 {
			return fmt.Errorf("%w: node %q dimensions must be positive", ErrInvalidSpec, node.ID)
		}
		nodeIDs[node.ID] = struct{}{}
	}
	edgeIDs := make(map[string]struct{}, len(spec.Edges))
	for _, edge := range spec.Edges {
		if strings.TrimSpace(edge.ID) == "" {
			return fmt.Errorf("%w: edge id is required", ErrInvalidSpec)
		}
		if _, exists := edgeIDs[edge.ID]; exists {
			return fmt.Errorf("%w: edge %q", ErrDuplicateID, edge.ID)
		}
		if _, exists := nodeIDs[edge.Source]; !exists {
			return fmt.Errorf("%w: edge %q source %q", ErrUnknownNode, edge.ID, edge.Source)
		}
		if _, exists := nodeIDs[edge.Target]; !exists {
			return fmt.Errorf("%w: edge %q target %q", ErrUnknownNode, edge.ID, edge.Target)
		}
		edgeIDs[edge.ID] = struct{}{}
	}
	return nil
}

func (engine Engine) ApplyPatch(spec DiagramSpec, patch DiagramPatch) (DiagramSpec, error) {
	if err := engine.Validate(spec); err != nil {
		return DiagramSpec{}, err
	}
	result := cloneSpec(spec)
	nodes := indexNodes(result.Nodes)
	edges := indexEdges(result.Edges)

	for _, id := range patch.RemoveEdgeIDs {
		if _, exists := edges[id]; !exists {
			return DiagramSpec{}, fmt.Errorf("%w: %q", ErrUnknownEdge, id)
		}
		delete(edges, id)
	}
	for _, id := range patch.RemoveNodeIDs {
		if _, exists := nodes[id]; !exists {
			return DiagramSpec{}, fmt.Errorf("%w: %q", ErrUnknownNode, id)
		}
		for _, edge := range edges {
			if edge.Source == id || edge.Target == id {
				return DiagramSpec{}, fmt.Errorf("%w: cannot remove node %q while edge %q refers to it", ErrInvalidSpec, id, edge.ID)
			}
		}
		delete(nodes, id)
	}
	for _, node := range patch.UpdateNodes {
		if _, exists := nodes[node.ID]; !exists {
			return DiagramSpec{}, fmt.Errorf("%w: %q", ErrUnknownNode, node.ID)
		}
		nodes[node.ID] = mergeNode(nodes[node.ID], node)
	}
	for _, node := range patch.AddNodes {
		if _, exists := nodes[node.ID]; exists {
			return DiagramSpec{}, fmt.Errorf("%w: node %q", ErrDuplicateID, node.ID)
		}
		nodes[node.ID] = node
	}
	for _, edge := range patch.UpdateEdges {
		if _, exists := edges[edge.ID]; !exists {
			return DiagramSpec{}, fmt.Errorf("%w: %q", ErrUnknownEdge, edge.ID)
		}
		edges[edge.ID] = mergeEdge(edges[edge.ID], edge)
	}
	for _, edge := range patch.AddEdges {
		if _, exists := edges[edge.ID]; exists {
			return DiagramSpec{}, fmt.Errorf("%w: edge %q", ErrDuplicateID, edge.ID)
		}
		edges[edge.ID] = edge
	}
	result.Nodes = sortedNodes(nodes)
	result.Edges = sortedEdges(edges)
	if err := engine.Validate(result); err != nil {
		return DiagramSpec{}, err
	}
	return result, nil
}

func (engine Engine) RenderXML(spec DiagramSpec) (string, error) {
	if err := engine.Validate(spec); err != nil {
		return "", err
	}
	name := strings.TrimSpace(spec.Name)
	if name == "" {
		name = "DrawPilot"
	}
	cells := []mxCell{{ID: "0"}, {ID: "1", Parent: "0"}}
	for _, node := range spec.Nodes {
		style := node.Style
		if style == "" {
			style = defaultNodeStyle
		}
		cells = append(cells, mxCell{ID: node.ID, Value: node.Label, Style: style, Vertex: "1", Parent: "1", Geometry: &mxGeometry{As: "geometry", X: node.X, Y: node.Y, Width: node.Width, Height: node.Height}})
	}
	for _, edge := range spec.Edges {
		style := edge.Style
		if style == "" {
			style = defaultEdgeStyle
		}
		cells = append(cells, mxCell{ID: edge.ID, Value: edge.Label, Style: style, Edge: "1", Parent: "1", Source: edge.Source, Target: edge.Target, Geometry: &mxGeometry{As: "geometry", Relative: "1"}})
	}
	document := mxFile{Diagrams: []mxDiagram{{Name: name, Model: mxGraphModel{Root: mxRoot{Cells: cells}}}}}
	var output bytes.Buffer
	encoder := xml.NewEncoder(&output)
	if err := encoder.Encode(document); err != nil {
		return "", fmt.Errorf("encode draw.io XML: %w", err)
	}
	if err := encoder.Flush(); err != nil {
		return "", fmt.Errorf("flush draw.io XML: %w", err)
	}
	return output.String(), nil
}

const (
	defaultNodeStyle = "rounded=1;whiteSpace=wrap;html=1;"
	defaultEdgeStyle = "edgeStyle=orthogonalEdgeStyle;rounded=0;orthogonalLoop=1;jettySize=auto;html=1;endArrow=block;"
)

type mxFile struct {
	XMLName  xml.Name    `xml:"mxfile"`
	Diagrams []mxDiagram `xml:"diagram"`
}

type mxDiagram struct {
	Name  string       `xml:"name,attr"`
	Model mxGraphModel `xml:"mxGraphModel"`
}

type mxGraphModel struct {
	Root mxRoot `xml:"root"`
}
type mxRoot struct {
	Cells []mxCell `xml:"mxCell"`
}

type mxCell struct {
	ID       string      `xml:"id,attr"`
	Value    string      `xml:"value,attr,omitempty"`
	Style    string      `xml:"style,attr,omitempty"`
	Vertex   string      `xml:"vertex,attr,omitempty"`
	Edge     string      `xml:"edge,attr,omitempty"`
	Parent   string      `xml:"parent,attr,omitempty"`
	Source   string      `xml:"source,attr,omitempty"`
	Target   string      `xml:"target,attr,omitempty"`
	Geometry *mxGeometry `xml:"mxGeometry,omitempty"`
}

type mxGeometry struct {
	As       string  `xml:"as,attr"`
	X        float64 `xml:"x,attr,omitempty"`
	Y        float64 `xml:"y,attr,omitempty"`
	Width    float64 `xml:"width,attr,omitempty"`
	Height   float64 `xml:"height,attr,omitempty"`
	Relative string  `xml:"relative,attr,omitempty"`
}

func cloneSpec(spec DiagramSpec) DiagramSpec {
	return DiagramSpec{Name: spec.Name, Nodes: append([]Node(nil), spec.Nodes...), Edges: append([]Edge(nil), spec.Edges...)}
}

func indexNodes(nodes []Node) map[string]Node {
	indexed := make(map[string]Node, len(nodes))
	for _, node := range nodes {
		indexed[node.ID] = node
	}
	return indexed
}

func indexEdges(edges []Edge) map[string]Edge {
	indexed := make(map[string]Edge, len(edges))
	for _, edge := range edges {
		indexed[edge.ID] = edge
	}
	return indexed
}

func sortedNodes(nodes map[string]Node) []Node {
	ids := make([]string, 0, len(nodes))
	for id := range nodes {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	result := make([]Node, 0, len(ids))
	for _, id := range ids {
		result = append(result, nodes[id])
	}
	return result
}

func sortedEdges(edges map[string]Edge) []Edge {
	ids := make([]string, 0, len(edges))
	for id := range edges {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	result := make([]Edge, 0, len(ids))
	for _, id := range ids {
		result = append(result, edges[id])
	}
	return result
}

func mergeNode(current, update Node) Node {
	if update.Label != "" {
		current.Label = update.Label
	}
	if update.X != 0 {
		current.X = update.X
	}
	if update.Y != 0 {
		current.Y = update.Y
	}
	if update.Width != 0 {
		current.Width = update.Width
	}
	if update.Height != 0 {
		current.Height = update.Height
	}
	if update.Style != "" {
		current.Style = update.Style
	}
	return current
}

func mergeEdge(current, update Edge) Edge {
	if update.Source != "" {
		current.Source = update.Source
	}
	if update.Target != "" {
		current.Target = update.Target
	}
	if update.Label != "" {
		current.Label = update.Label
	}
	if update.Style != "" {
		current.Style = update.Style
	}
	return current
}
