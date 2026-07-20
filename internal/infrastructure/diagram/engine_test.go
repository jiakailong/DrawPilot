package diagram

import (
	"encoding/xml"
	"errors"
	"strings"
	"testing"
)

func TestApplyPatchRejectsInvalidPatchTarget(t *testing.T) {
	_, err := NewEngine().ApplyPatch(
		DiagramSpec{Nodes: []Node{{ID: "a", Label: "A", Width: 120, Height: 60}}},
		DiagramPatch{UpdateNodes: []Node{{ID: "missing", Label: "Missing", Width: 120, Height: 60}}},
	)
	if !errors.Is(err, ErrUnknownNode) {
		t.Fatalf("ApplyPatch() error = %v, want ErrUnknownNode", err)
	}
}

func TestRenderXMLProducesValidatedDrawioDocument(t *testing.T) {
	spec := DiagramSpec{
		Name: "checkout",
		Nodes: []Node{
			{ID: "checkout", Label: "Checkout <Service>", X: 40, Y: 40, Width: 140, Height: 60},
			{ID: "order", Label: "Order", X: 260, Y: 40, Width: 120, Height: 60},
		},
		Edges: []Edge{{ID: "checkout-order", Source: "checkout", Target: "order", Label: "creates"}},
	}

	rendered, err := NewEngine().RenderXML(spec)
	if err != nil {
		t.Fatalf("RenderXML() error = %v", err)
	}
	if !strings.HasPrefix(rendered, "<mxfile") || !strings.HasSuffix(rendered, "</mxfile>") {
		t.Fatalf("RenderXML() = %q", rendered)
	}
	var parsed struct {
		XMLName xml.Name `xml:"mxfile"`
	}
	if err := xml.Unmarshal([]byte(rendered), &parsed); err != nil {
		t.Fatalf("generated XML is invalid: %v", err)
	}
	if !strings.Contains(rendered, "Checkout &lt;Service&gt;") {
		t.Fatalf("RenderXML() did not escape node label: %s", rendered)
	}
}
