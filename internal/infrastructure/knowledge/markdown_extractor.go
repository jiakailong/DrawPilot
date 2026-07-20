package knowledge

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"strings"
)

type MarkdownExtractor struct{}

func NewMarkdownExtractor() MarkdownExtractor { return MarkdownExtractor{} }

func (MarkdownExtractor) Supports(contentType string) bool {
	return strings.EqualFold(strings.TrimSpace(contentType), "text/markdown") || strings.EqualFold(strings.TrimSpace(contentType), "text/x-markdown")
}

func (MarkdownExtractor) Extract(ctx context.Context, reader io.Reader) (ExtractedDocument, error) {
	if err := ctx.Err(); err != nil {
		return ExtractedDocument{}, err
	}
	scanner := bufio.NewScanner(reader)
	scanner.Buffer(make([]byte, 4*1024), 2*1024*1024)
	heading := make([]string, 0, 6)
	sections := make([]Section, 0)
	var paragraph []string
	flush := func() {
		text := strings.TrimSpace(strings.Join(paragraph, "\n"))
		paragraph = nil
		if text == "" {
			return
		}
		sections = append(sections, Section{HeadingPath: append([]string(nil), heading...), Text: text})
	}
	for scanner.Scan() {
		if err := ctx.Err(); err != nil {
			return ExtractedDocument{}, err
		}
		line := scanner.Text()
		level, title, isHeading := markdownHeading(line)
		if isHeading {
			flush()
			for len(heading) >= level {
				heading = heading[:len(heading)-1]
			}
			heading = append(heading, title)
			continue
		}
		if strings.TrimSpace(line) == "" {
			flush()
			continue
		}
		paragraph = append(paragraph, line)
	}
	if err := scanner.Err(); err != nil {
		return ExtractedDocument{}, fmt.Errorf("read markdown: %w", err)
	}
	flush()
	return ExtractedDocument{Sections: sections}, nil
}

func markdownHeading(line string) (int, string, bool) {
	trimmed := strings.TrimSpace(line)
	level := 0
	for level < len(trimmed) && trimmed[level] == '#' {
		level++
	}
	if level == 0 || level > 6 || len(trimmed) == level || trimmed[level] != ' ' {
		return 0, "", false
	}
	title := strings.TrimSpace(strings.Trim(trimmed[level:], "#"))
	return level, title, title != ""
}
