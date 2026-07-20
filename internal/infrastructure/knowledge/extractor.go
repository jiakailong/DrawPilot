package knowledge

import (
	"context"
	"io"
)

type ExtractedDocument struct {
	Title    string
	Sections []Section
}

type Section struct {
	Page        int
	HeadingPath []string
	Text        string
}

type Extractor interface {
	Supports(contentType string) bool
	Extract(context.Context, io.Reader) (ExtractedDocument, error)
}
