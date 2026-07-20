package knowledge

import (
	"context"
	"fmt"
	"strings"

	domainknowledge "drawpilot/internal/domain/knowledge"
	"gorm.io/gorm"
)

type MySQLLexicalStore struct{ db *gorm.DB }

func NewMySQLLexicalStore(db *gorm.DB) (*MySQLLexicalStore, error) {
	if db == nil || db.Dialector.Name() != "mysql" {
		return nil, fmt.Errorf("mysql database is required for lexical knowledge search")
	}
	return &MySQLLexicalStore{db: db}, nil
}

func (s *MySQLLexicalStore) Search(ctx context.Context, scope domainknowledge.Scope, query string, limit int) ([]domainknowledge.Candidate, error) {
	validated, err := domainknowledge.NewScope(scope.UserID, scope.KnowledgeBaseIDs)
	if err != nil {
		return nil, err
	}
	query = strings.TrimSpace(query)
	if query == "" || len(validated.KnowledgeBaseIDs) == 0 || limit <= 0 {
		return []domainknowledge.Candidate{}, nil
	}
	placeholders := strings.TrimRight(strings.Repeat("?,", len(validated.KnowledgeBaseIDs)), ",")
	args := make([]any, 0, len(validated.KnowledgeBaseIDs)+3)
	args = append(args, query, validated.UserID)
	for _, id := range validated.KnowledgeBaseIDs {
		args = append(args, id)
	}
	args = append(args, query, limit)
	statement := `SELECT id AS chunk_id, document_id, knowledge_base_id, title, content, page, heading_path, MATCH(title, content) AGAINST (? IN NATURAL LANGUAGE MODE) AS score FROM knowledge_chunks WHERE user_id = ? AND knowledge_base_id IN (` + placeholders + `) AND MATCH(title, content) AGAINST (? IN NATURAL LANGUAGE MODE) ORDER BY score DESC LIMIT ?`
	var rows []struct {
		ChunkID         string `gorm:"column:chunk_id"`
		DocumentID      string `gorm:"column:document_id"`
		KnowledgeBaseID string `gorm:"column:knowledge_base_id"`
		Title           string
		Content         string
		Page            int
		HeadingPath     string `gorm:"column:heading_path"`
		Score           float64
	}
	if err := s.db.WithContext(ctx).Raw(statement, args...).Scan(&rows).Error; err != nil {
		return nil, fmt.Errorf("mysql lexical search: %w", err)
	}
	result := make([]domainknowledge.Candidate, 0, len(rows))
	for index, row := range rows {
		result = append(result, domainknowledge.Candidate{ChunkID: row.ChunkID, DocumentID: row.DocumentID, KnowledgeBaseID: row.KnowledgeBaseID, Title: row.Title, Content: row.Content, Page: row.Page, HeadingPath: row.HeadingPath, Rank: index + 1, Score: row.Score})
	}
	return result, nil
}
