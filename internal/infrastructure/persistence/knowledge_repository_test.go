package persistence

import (
	"context"
	"errors"
	"testing"

	"drawpilot/internal/domain/knowledge"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestKnowledgeRepositoryNeverReturnsAnotherUsersKnowledgeBase(t *testing.T) {
	repo := newKnowledgeRepository(t)
	kb, err := repo.CreateKnowledgeBase(context.Background(), "user-a", "流程规范")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := repo.GetKnowledgeBase(context.Background(), "user-b", kb.ID); !errors.Is(err, knowledge.ErrNotFound) {
		t.Fatalf("GetKnowledgeBase() error = %v, want ErrNotFound", err)
	}
}

func TestCreateDocumentVersionUsesContentHashAndCreatesOnePendingJob(t *testing.T) {
	repo := newKnowledgeRepository(t)
	ctx := context.Background()
	kb, err := repo.CreateKnowledgeBase(ctx, "u1", "流程规范")
	if err != nil {
		t.Fatal(err)
	}
	input := CreateVersionInput{UserID: "u1", KnowledgeBaseID: kb.ID, DisplayName: "policy.md", SHA256: "abc", ObjectKey: "u1/" + kb.ID + "/abc", ContentType: "text/markdown", SizeBytes: 12}
	version, job, err := repo.CreateDocumentVersion(ctx, input)
	if err != nil || version.Status != knowledge.DocumentPending || job.Status != knowledge.JobPending {
		t.Fatalf("CreateDocumentVersion() version=%+v job=%+v err=%v", version, job, err)
	}
	duplicate, duplicateJob, err := repo.CreateDocumentVersion(ctx, input)
	if err != nil || duplicate.ID != version.ID || duplicateJob.ID != job.ID {
		t.Fatalf("duplicate version=%+v job=%+v err=%v", duplicate, duplicateJob, err)
	}
}

func TestDeleteDocumentRemovesLexicalChunksAndMarksAllVersionsDeleted(t *testing.T) {
	repo := newKnowledgeRepository(t)
	ctx := context.Background()
	kb, err := repo.CreateKnowledgeBase(ctx, "u1", "流程规范")
	if err != nil {
		t.Fatal(err)
	}
	version, job, err := repo.CreateDocumentVersion(ctx, CreateVersionInput{UserID: "u1", KnowledgeBaseID: kb.ID, DisplayName: "policy.md", SHA256: "def", ObjectKey: "u1/" + kb.ID + "/def", ContentType: "text/markdown", SizeBytes: 12})
	if err != nil {
		t.Fatal(err)
	}
	if err := repo.CompleteIngestion(ctx, job.ID, []knowledge.IndexedChunk{{ID: "chunk-1", VersionID: version.ID, DocumentID: version.DocumentID, UserID: "u1", KnowledgeBaseID: kb.ID, Title: "审批", Content: "审批由主管完成", ParentContent: "审批由主管完成", VectorID: "vector-1"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.DeleteDocument(ctx, "u1", kb.ID, version.DocumentID); err != nil {
		t.Fatal(err)
	}
	var chunks int64
	if err := repo.db.Model(&knowledgeChunkModel{}).Where("document_id = ?", version.DocumentID).Count(&chunks).Error; err != nil {
		t.Fatal(err)
	}
	if chunks != 0 {
		t.Fatalf("lexical chunks=%d, want 0 after deletion", chunks)
	}
	var stored knowledgeDocumentVersionModel
	if err := repo.db.Where("id = ?", version.ID).Take(&stored).Error; err != nil {
		t.Fatal(err)
	}
	if stored.Status != string(knowledge.DocumentDeleted) {
		t.Fatalf("status=%q, want %q", stored.Status, knowledge.DocumentDeleted)
	}
}

func TestMarkIndexingTransitionsPendingVersionAndJob(t *testing.T) {
	repo := newKnowledgeRepository(t)
	ctx := context.Background()
	kb, err := repo.CreateKnowledgeBase(ctx, "u1", "流程规范")
	if err != nil {
		t.Fatal(err)
	}
	version, job, err := repo.CreateDocumentVersion(ctx, CreateVersionInput{UserID: "u1", KnowledgeBaseID: kb.ID, DisplayName: "policy.md", SHA256: "ghi", ObjectKey: "u1/" + kb.ID + "/ghi", ContentType: "text/markdown", SizeBytes: 12})
	if err != nil {
		t.Fatal(err)
	}
	if err := repo.MarkIndexing(ctx, job.ID); err != nil {
		t.Fatalf("MarkIndexing() error = %v", err)
	}
	var versionRow knowledgeDocumentVersionModel
	var jobRow knowledgeIngestionJobModel
	if err := repo.db.Where("id = ?", version.ID).Take(&versionRow).Error; err != nil {
		t.Fatal(err)
	}
	if err := repo.db.Where("id = ?", job.ID).Take(&jobRow).Error; err != nil {
		t.Fatal(err)
	}
	if versionRow.Status != string(knowledge.DocumentIndexing) || jobRow.Status != string(knowledge.JobRunning) || jobRow.StartedAt == nil {
		t.Fatalf("version=%+v job=%+v", versionRow, jobRow)
	}
}

func TestRecordFailureRetriesTwiceThenMarksDocumentFailed(t *testing.T) {
	repo := newKnowledgeRepository(t)
	ctx := context.Background()
	kb, err := repo.CreateKnowledgeBase(ctx, "u1", "流程规范")
	if err != nil {
		t.Fatal(err)
	}
	version, job, err := repo.CreateDocumentVersion(ctx, CreateVersionInput{UserID: "u1", KnowledgeBaseID: kb.ID, DisplayName: "policy.md", SHA256: "retry", ObjectKey: "u1/" + kb.ID + "/retry", ContentType: "text/markdown", SizeBytes: 12})
	if err != nil {
		t.Fatal(err)
	}
	for attempt := 1; attempt <= 3; attempt++ {
		if err := repo.MarkIndexing(ctx, job.ID); err != nil {
			t.Fatalf("attempt %d MarkIndexing() error = %v", attempt, err)
		}
		retry, err := repo.RecordFailure(ctx, job.ID, "ingestion_failed")
		if err != nil {
			t.Fatalf("attempt %d RecordFailure() error = %v", attempt, err)
		}
		if retry != (attempt < 3) {
			t.Fatalf("attempt %d retry=%v", attempt, retry)
		}
	}
	var versionRow knowledgeDocumentVersionModel
	var jobRow knowledgeIngestionJobModel
	if err := repo.db.Where("id = ?", version.ID).Take(&versionRow).Error; err != nil {
		t.Fatal(err)
	}
	if err := repo.db.Where("id = ?", job.ID).Take(&jobRow).Error; err != nil {
		t.Fatal(err)
	}
	if versionRow.Status != string(knowledge.DocumentFailed) || jobRow.Status != string(knowledge.JobFailed) || jobRow.Attempts != 3 {
		t.Fatalf("version=%+v job=%+v", versionRow, jobRow)
	}
}

func newKnowledgeRepository(t *testing.T) *KnowledgeRepository {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	repo, err := NewKnowledgeRepository(db)
	if err != nil {
		t.Fatal(err)
	}
	return repo
}
