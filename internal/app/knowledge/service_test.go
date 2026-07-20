package knowledge

import (
	"bytes"
	"context"
	"errors"
	"io"
	"testing"

	domainknowledge "drawpilot/internal/domain/knowledge"
)

func TestUploadDocumentRequiresConsentAndQueuesPendingJob(t *testing.T) {
	repository := &fakeRepository{}
	objects := &memoryObjects{objects: map[string][]byte{}}
	queue := &recordingQueue{}
	service, err := NewService(repository, objects, queue)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := service.UploadDocument(context.Background(), "u1", "kb1", Upload{DisplayName: "policy.md", ContentType: "text/markdown", Reader: bytes.NewBufferString("# 审批"), SizeBytes: 9, Consent: false}); !errors.Is(err, domainknowledge.ErrConsentRequired) {
		t.Fatalf("UploadDocument() error=%v, want ErrConsentRequired", err)
	}
	version, job, err := service.UploadDocument(context.Background(), "u1", "kb1", Upload{DisplayName: "policy.md", ContentType: "text/markdown", Reader: bytes.NewBufferString("# 审批"), SizeBytes: 9, Consent: true})
	if err != nil || version.Status != domainknowledge.DocumentPending || job.Status != domainknowledge.JobPending || queue.jobID != job.ID {
		t.Fatalf("UploadDocument() version=%+v job=%+v queue=%q err=%v", version, job, queue.jobID, err)
	}
}

type fakeRepository struct{}

func (*fakeRepository) CreateDocumentVersion(_ context.Context, input CreateVersionInput) (domainknowledge.DocumentVersion, domainknowledge.IngestionJob, error) {
	return domainknowledge.DocumentVersion{ID: "v1", DocumentID: "d1", Status: domainknowledge.DocumentPending, ObjectKey: input.ObjectKey}, domainknowledge.IngestionJob{ID: "j1", VersionID: "v1", Status: domainknowledge.JobPending}, nil
}

type memoryObjects struct{ objects map[string][]byte }

func (m *memoryObjects) Put(_ context.Context, key string, reader io.Reader, _ int64, _ string) error {
	data, err := io.ReadAll(reader)
	if err == nil {
		m.objects[key] = data
	}
	return err
}
func (m *memoryObjects) Move(_ context.Context, source, target string) error {
	m.objects[target] = m.objects[source]
	delete(m.objects, source)
	return nil
}
func (m *memoryObjects) Delete(_ context.Context, key string) error {
	delete(m.objects, key)
	return nil
}
func (m *memoryObjects) Get(context.Context, string) (io.ReadCloser, error) { return nil, nil }

type recordingQueue struct{ jobID string }

func (q *recordingQueue) Enqueue(_ context.Context, jobID string) error { q.jobID = jobID; return nil }
