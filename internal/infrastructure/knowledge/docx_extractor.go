package knowledge

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/xml"
	"fmt"
	"io"
	"strings"

	domainknowledge "drawpilot/internal/domain/knowledge"
)

const defaultDOCXUncompressedLimit int64 = 100 << 20

type DOCXExtractor struct{ maxUncompressedBytes int64 }

func NewDOCXExtractor(maxUncompressedBytes int64) DOCXExtractor {
	if maxUncompressedBytes <= 0 {
		maxUncompressedBytes = defaultDOCXUncompressedLimit
	}
	return DOCXExtractor{maxUncompressedBytes: maxUncompressedBytes}
}

func (DOCXExtractor) Supports(contentType string) bool {
	return strings.EqualFold(strings.TrimSpace(contentType), "application/vnd.openxmlformats-officedocument.wordprocessingml.document")
}

func (e DOCXExtractor) Extract(ctx context.Context, reader io.Reader) (ExtractedDocument, error) {
	data, err := io.ReadAll(reader)
	if err != nil {
		return ExtractedDocument{}, fmt.Errorf("read docx: %w", err)
	}
	archive, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return ExtractedDocument{}, fmt.Errorf("open docx: %w", err)
	}
	var total int64
	var documentFile *zip.File
	for _, file := range archive.File {
		total += int64(file.UncompressedSize64)
		if total > e.maxUncompressedBytes {
			return ExtractedDocument{}, domainknowledge.ErrDocumentTooLarge
		}
		if file.Name == "word/document.xml" {
			documentFile = file
		}
	}
	if documentFile == nil {
		return ExtractedDocument{}, domainknowledge.ErrDocumentTextUnavailable
	}
	opened, err := documentFile.Open()
	if err != nil {
		return ExtractedDocument{}, fmt.Errorf("open docx document xml: %w", err)
	}
	defer opened.Close()
	return extractDOCXParagraphs(ctx, opened)
}

func extractDOCXParagraphs(ctx context.Context, reader io.Reader) (ExtractedDocument, error) {
	decoder := xml.NewDecoder(reader)
	sections := make([]Section, 0)
	inParagraph, inText := false, false
	var paragraph strings.Builder
	flush := func() {
		text := strings.TrimSpace(paragraph.String())
		paragraph.Reset()
		if text != "" {
			sections = append(sections, Section{Text: text})
		}
	}
	for {
		if err := ctx.Err(); err != nil {
			return ExtractedDocument{}, err
		}
		token, err := decoder.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return ExtractedDocument{}, fmt.Errorf("parse docx xml: %w", err)
		}
		switch typed := token.(type) {
		case xml.StartElement:
			if typed.Name.Local == "p" {
				inParagraph = true
			}
			if inParagraph && typed.Name.Local == "t" {
				inText = true
			}
		case xml.CharData:
			if inParagraph && inText {
				paragraph.Write([]byte(typed))
			}
		case xml.EndElement:
			if typed.Name.Local == "t" {
				inText = false
			}
			if typed.Name.Local == "p" {
				flush()
				inParagraph = false
			}
		}
	}
	flush()
	if len(sections) == 0 {
		return ExtractedDocument{}, domainknowledge.ErrDocumentTextUnavailable
	}
	return ExtractedDocument{Sections: sections}, nil
}
