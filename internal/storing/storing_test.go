package storing_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"vyshbuild/internal/storing"
)

type memoryRepo struct {
	mu      sync.Mutex
	items   map[string]storing.Submission
	saveErr error
	pingErr error
}

func newMemoryRepo() *memoryRepo {
	return &memoryRepo{items: make(map[string]storing.Submission)}
}

func (r *memoryRepo) Save(_ context.Context, sub storing.Submission) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.saveErr != nil {
		return r.saveErr
	}
	r.items[sub.ID] = sub
	return nil
}

func (r *memoryRepo) FindByID(_ context.Context, id string) (storing.Submission, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	sub, ok := r.items[id]
	if !ok {
		return storing.Submission{}, storing.ErrNotFound
	}
	return sub, nil
}

func (r *memoryRepo) ListByAssignment(_ context.Context, assignmentID string) ([]storing.Submission, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]storing.Submission, 0)
	for _, s := range r.items {
		if s.AssignmentID == assignmentID {
			out = append(out, s)
		}
	}
	return out, nil
}

func (r *memoryRepo) Ping(_ context.Context) error {
	return r.pingErr
}

func TestLocalFileStoreSaveOpenDeleteAndLimit(t *testing.T) {
	dir := t.TempDir()
	fs, err := storing.NewLocalFileStore(dir)
	if err != nil {
		t.Fatalf("NewLocalFileStore: %v", err)
	}

	size, hash, err := fs.Save(context.Background(), "artifact.bin", strings.NewReader("hello world"), 1024)
	if err != nil {
		t.Fatalf("Save: %v", err)
	}
	if size != 11 {
		t.Fatalf("expected size 11, got %d", size)
	}
	if len(hash) != 64 {
		t.Fatalf("expected 64-char sha256 hex, got %q", hash)
	}

	rc, err := fs.Open("artifact.bin")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	data, _ := io.ReadAll(rc)
	_ = rc.Close()
	if string(data) != "hello world" {
		t.Fatalf("unexpected file contents: %q", string(data))
	}

	// Empty 0-byte file must be accepted so File Analysis can classify it as FAILED.
	emptySize, _, err := fs.Save(context.Background(), "empty.bin", bytes.NewReader(nil), 1024)
	if err != nil || emptySize != 0 {
		t.Fatalf("expected 0-byte save to succeed, got size=%d err=%v", emptySize, err)
	}

	// Oversized upload must fail and leave no file behind.
	_, _, err = fs.Save(context.Background(), "big.bin", bytes.NewReader(make([]byte, 20)), 10)
	if !errors.Is(err, storing.ErrFileTooLarge) {
		t.Fatalf("expected ErrFileTooLarge, got %v", err)
	}
	if _, statErr := os.Stat(filepath.Join(dir, "big.bin")); !os.IsNotExist(statErr) {
		t.Fatalf("expected oversized file not to exist on disk")
	}

	// Path traversal key must be rejected.
	if _, _, err := fs.Save(context.Background(), "../escape.bin", strings.NewReader("x"), 100); !errors.Is(err, storing.ErrValidation) {
		t.Fatalf("expected ErrValidation for traversal key, got %v", err)
	}

	if err := fs.Delete("artifact.bin"); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if _, err := fs.Open("artifact.bin"); !errors.Is(err, storing.ErrNotFound) {
		t.Fatalf("expected ErrNotFound after delete, got %v", err)
	}
}

func TestServiceRollsBackFileOnRepoErrorAndSanitizesName(t *testing.T) {
	dir := t.TempDir()
	fs, err := storing.NewLocalFileStore(dir)
	if err != nil {
		t.Fatalf("NewLocalFileStore: %v", err)
	}
	repo := newMemoryRepo()
	svc := storing.NewService(repo, fs, 1024)

	sub, err := svc.CreateSubmission(context.Background(), " ivanov ", " hw-03 ", `../../secret/project.zip`, strings.NewReader("zipbytes"))
	if err != nil {
		t.Fatalf("CreateSubmission: %v", err)
	}
	if sub.StudentID != "ivanov" || sub.AssignmentID != "hw-03" || sub.FileName != "project.zip" {
		t.Fatalf("unexpected sanitized submission: %+v", sub)
	}

	// Simulate DB failure -> file must be cleaned up.
	repo.saveErr = errors.New("db down")
	_, err = svc.CreateSubmission(context.Background(), "petrov", "hw-03", "fail.zip", strings.NewReader("data"))
	if err == nil {
		t.Fatalf("expected error when repo.Save fails")
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 {
		t.Fatalf("expected rollback to remove failed artifact, found %d files", len(entries))
	}
}

func TestStoringHTTPEndpoints(t *testing.T) {
	dir := t.TempDir()
	fs, err := storing.NewLocalFileStore(dir)
	if err != nil {
		t.Fatalf("NewLocalFileStore: %v", err)
	}
	repo := newMemoryRepo()
	svc := storing.NewService(repo, fs, 1024)
	h := storing.NewHandler(svc, 1024, slog.New(slog.NewTextHandler(io.Discard, nil)))

	// Upload valid submission.
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	_ = mw.WriteField("studentId", "sidorov")
	_ = mw.WriteField("assignmentId", "hw-03")
	part, _ := mw.CreateFormFile("file", "solution.zip")
	_, _ = part.Write([]byte("PK-test-content"))
	_ = mw.Close()

	req := httptest.NewRequest(http.MethodPost, "/submissions", &body)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d: %s", rec.Code, rec.Body.String())
	}

	var created storing.Submission
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if created.ID == "" || created.FileName != "solution.zip" || created.FileSize != 15 {
		t.Fatalf("unexpected submission payload: %+v", created)
	}

	// Download file.
	dlReq := httptest.NewRequest(http.MethodGet, "/submissions/"+created.ID+"/file", nil)
	dlRec := httptest.NewRecorder()
	h.ServeHTTP(dlRec, dlReq)
	if dlRec.Code != http.StatusOK || dlRec.Body.String() != "PK-test-content" {
		t.Fatalf("unexpected download: status=%d body=%q", dlRec.Code, dlRec.Body.String())
	}

	// Invalid UUID -> 400.
	badReq := httptest.NewRequest(http.MethodGet, "/submissions/not-a-uuid", nil)
	badRec := httptest.NewRecorder()
	h.ServeHTTP(badRec, badReq)
	if badRec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for invalid UUID, got %d", badRec.Code)
	}

	// Missing submission -> 404.
	missReq := httptest.NewRequest(http.MethodGet, "/submissions/11111111-1111-1111-1111-111111111111", nil)
	missRec := httptest.NewRecorder()
	h.ServeHTTP(missRec, missReq)
	if missRec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for unknown submission, got %d", missRec.Code)
	}

	// Health check -> 200 when healthy, 503 when DB unreachable.
	okHealth := httptest.NewRecorder()
	h.ServeHTTP(okHealth, httptest.NewRequest(http.MethodGet, "/health", nil))
	if okHealth.Code != http.StatusOK {
		t.Fatalf("expected 200 health, got %d", okHealth.Code)
	}
	repo.pingErr = errors.New("connection refused")
	downHealth := httptest.NewRecorder()
	h.ServeHTTP(downHealth, httptest.NewRequest(http.MethodGet, "/health", nil))
	if downHealth.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 when db down, got %d", downHealth.Code)
	}
}
