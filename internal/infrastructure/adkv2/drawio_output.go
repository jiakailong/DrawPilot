package adkv2

import (
	"encoding/xml"
	"fmt"
	"strings"
)

const drawIOMXFileClosingTag = "</mxfile>"

// normalizeDrawIOOutput keeps conversational text untouched, but when an
// agent attempts to return a Draw.io document it extracts and validates the
// mxfile envelope before the HTTP layer can deliver it to the canvas.
func normalizeDrawIOOutput(output string) (string, error) {
	trimmed := strings.TrimSpace(output)
	start := strings.Index(trimmed, "<mxfile")
	if start < 0 {
		return trimmed, nil
	}
	end := strings.LastIndex(trimmed, drawIOMXFileClosingTag)
	if end < start {
		return "", fmt.Errorf("agent returned an incomplete draw.io mxfile document")
	}
	result := trimmed[start : end+len(drawIOMXFileClosingTag)]
	var document struct {
		XMLName xml.Name `xml:"mxfile"`
	}
	if err := xml.Unmarshal([]byte(result), &document); err != nil {
		return "", fmt.Errorf("agent returned invalid draw.io XML: %w", err)
	}
	if document.XMLName.Local != "mxfile" {
		return "", fmt.Errorf("agent returned XML root %q; expected mxfile", document.XMLName.Local)
	}
	return result, nil
}
