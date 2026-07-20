package knowledge

import (
	"bytes"
	"context"
	"io"
	"strings"

	domainknowledge "drawpilot/internal/domain/knowledge"
	"rsc.io/pdf"
)

type PDFExtractor struct{}

func NewPDFExtractor() PDFExtractor { return PDFExtractor{} }

func (PDFExtractor) Supports(contentType string) bool {
	return strings.EqualFold(strings.TrimSpace(contentType), "application/pdf")
}

func (PDFExtractor) Extract(ctx context.Context, reader io.Reader) (document ExtractedDocument, err error) {
	data, err := io.ReadAll(reader)
	if err != nil || len(data) < 100 {
		return ExtractedDocument{}, domainknowledge.ErrDocumentTextUnavailable
	}
	// rsc.io/pdf exposes parsing errors for malformed and encrypted PDFs. A
	// caller receives the same safe user-facing error as a scanned PDF: no OCR
	// is attempted and no partial index is produced.
	defer func() {
		if recover() != nil {
			document, err = ExtractedDocument{}, domainknowledge.ErrDocumentTextUnavailable
		}
	}()
	parsed, parseErr := pdf.NewReader(bytes.NewReader(data), int64(len(data)))
	if parseErr != nil {
		return ExtractedDocument{}, domainknowledge.ErrDocumentTextUnavailable
	}
	sections := make([]Section, 0, parsed.NumPage())
	for pageNumber := 1; pageNumber <= parsed.NumPage(); pageNumber++ {
		if err := ctx.Err(); err != nil {
			return ExtractedDocument{}, err
		}
		var text strings.Builder
		for _, part := range parsed.Page(pageNumber).Content().Text {
			text.WriteString(part.S)
		}
		if content := strings.TrimSpace(text.String()); content != "" {
			sections = append(sections, Section{Page: pageNumber, Text: content})
		}
	}
	if len(sections) == 0 {
		return ExtractedDocument{}, domainknowledge.ErrDocumentTextUnavailable
	}
	return ExtractedDocument{Sections: sections}, nil
}
