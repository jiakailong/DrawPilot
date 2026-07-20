package knowledge

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
)

type ChunkingConfig struct {
	ChildMinChars  int
	ChildMaxChars  int
	OverlapChars   int
	ParentMaxChars int
}

func DefaultChunkingConfig() ChunkingConfig {
	return ChunkingConfig{ChildMinChars: 300, ChildMaxChars: 500, OverlapChars: 60, ParentMaxChars: 1200}
}

type Chunk struct {
	ID            string
	Title         string
	Content       string
	ParentContent string
	HeadingPath   string
	Page          int
	Ordinal       int
}

func ChunkDocument(document ExtractedDocument, config ChunkingConfig) ([]Chunk, error) {
	if config.ChildMinChars < 1 || config.ChildMaxChars < config.ChildMinChars || config.OverlapChars < 0 || config.OverlapChars >= config.ChildMaxChars || config.ParentMaxChars < config.ChildMaxChars {
		return nil, fmt.Errorf("invalid chunking configuration")
	}
	chunks := make([]Chunk, 0)
	ordinal := 0
	for _, section := range document.Sections {
		text := strings.TrimSpace(section.Text)
		if text == "" {
			continue
		}
		for _, content := range splitIntoChunks([]rune(text), config) {
			ordinal++
			heading := strings.Join(section.HeadingPath, " / ")
			sum := sha256.Sum256([]byte(fmt.Sprintf("%s|%d|%d|%s", document.Title, section.Page, ordinal, content)))
			chunks = append(chunks, Chunk{ID: hex.EncodeToString(sum[:]), Title: document.Title, Content: content, HeadingPath: heading, Page: section.Page, Ordinal: ordinal})
		}
	}
	for index := range chunks {
		chunks[index].ParentContent = parentWindow(chunks, index, config.ParentMaxChars)
	}
	return chunks, nil
}

func splitIntoChunks(text []rune, config ChunkingConfig) []string {
	if len(text) <= config.ChildMaxChars {
		return []string{string(text)}
	}
	result := make([]string, 0, (len(text)/config.ChildMaxChars)+1)
	start := 0
	for start < len(text) {
		end := start + config.ChildMaxChars
		if end >= len(text) {
			result = append(result, string(text[start:]))
			break
		}
		cut := end
		for candidate := end; candidate > start+config.ChildMinChars; candidate-- {
			if isSentenceBoundary(text[candidate-1]) {
				cut = candidate
				break
			}
		}
		result = append(result, string(text[start:cut]))
		start = cut - config.OverlapChars
	}
	return result
}

func isSentenceBoundary(value rune) bool {
	return strings.ContainsRune("。！？；.!?;\n", value)
}

func parentWindow(chunks []Chunk, index, maxChars int) string {
	parts := []string{chunks[index].Content}
	used := len([]rune(chunks[index].Content))
	for offset := 1; used < maxChars && (index-offset >= 0 || index+offset < len(chunks)); offset++ {
		for _, candidate := range []int{index - offset, index + offset} {
			if candidate < 0 || candidate >= len(chunks) || chunks[candidate].HeadingPath != chunks[index].HeadingPath {
				continue
			}
			content := chunks[candidate].Content
			if used+len([]rune(content)) > maxChars {
				continue
			}
			if candidate < index {
				parts = append([]string{content}, parts...)
			} else {
				parts = append(parts, content)
			}
			used += len([]rune(content))
		}
	}
	return strings.Join(parts, "\n")
}
