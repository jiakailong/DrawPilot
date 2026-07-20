package knowledge

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	domainknowledge "drawpilot/internal/domain/knowledge"
)

func TestMarkdownChunkerPreservesHeadingPathAndOverlap(t *testing.T) {
	chunks, err := ChunkDocument(ExtractedDocument{Sections: []Section{{HeadingPath: []string{"审批"}, Text: strings.Repeat("流程内容。", 180)}}}, DefaultChunkingConfig())
	if err != nil || len(chunks) < 2 || chunks[0].HeadingPath != "审批" {
		t.Fatalf("ChunkDocument() chunks=%+v err=%v", chunks, err)
	}
	if !strings.HasSuffix(chunks[0].Content, chunks[1].Content[:60]) {
		t.Fatalf("expected a 60-character overlap, first=%q second=%q", chunks[0].Content[len(chunks[0].Content)-80:], chunks[1].Content[:80])
	}
}

func TestDOCXRejectsZipBombAndExtractsParagraphTextOnly(t *testing.T) {
	tooLarge := docxFixture(t, `<w:p><w:t>审批条件</w:t></w:p>`, 101)
	if _, err := NewDOCXExtractor(100).Extract(context.Background(), bytes.NewReader(tooLarge)); !errors.Is(err, domainknowledge.ErrDocumentTooLarge) {
		t.Fatalf("zip bomb error = %v", err)
	}
	valid := docxFixture(t, `<w:p><w:t>审批条件</w:t></w:p>`, 0)
	document, err := NewDOCXExtractor(1024).Extract(context.Background(), bytes.NewReader(valid))
	if err != nil || len(document.Sections) != 1 || document.Sections[0].Text != "审批条件" {
		t.Fatalf("Extract() document=%+v err=%v", document, err)
	}
}

func TestMarkdownExtractorTracksHeadingPath(t *testing.T) {
	document, err := NewMarkdownExtractor().Extract(context.Background(), strings.NewReader("# 制度\n## 审批\n主管审批。"))
	if err != nil || len(document.Sections) != 1 || strings.Join(document.Sections[0].HeadingPath, "/") != "制度/审批" {
		t.Fatalf("Extract() document=%+v err=%v", document, err)
	}
}

func TestPDFWithoutExtractableTextReturnsDocumentTextUnavailable(t *testing.T) {
	_, err := NewPDFExtractor().Extract(context.Background(), bytes.NewReader([]byte("%PDF-1.4\nno extractable content\n%%EOF")))
	if !errors.Is(err, domainknowledge.ErrDocumentTextUnavailable) {
		t.Fatalf("Extract() error = %v, want ErrDocumentTextUnavailable", err)
	}
}

func docxFixture(t *testing.T, body string, padding int) []byte {
	t.Helper()
	var output bytes.Buffer
	writer := zip.NewWriter(&output)
	file, err := writer.Create("word/document.xml")
	if err != nil {
		t.Fatal(err)
	}
	content := `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>` + body + strings.Repeat("x", padding) + `</w:body></w:document>`
	if _, err := file.Write([]byte(content)); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return output.Bytes()
}
