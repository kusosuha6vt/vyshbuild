package storing

import (
	"context"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"time"

	"github.com/google/uuid"
)

// Service orchestrates artifact persistence and submission metadata storage.
type Service struct {
	repo        Repository
	fileStore   FileStore
	maxFileSize int64
	now         func() time.Time
}

// NewService creates a storing Service with explicit dependencies.
func NewService(repo Repository, fileStore FileStore, maxFileSize int64) *Service {
	if maxFileSize <= 0 {
		maxFileSize = DefaultMaxFileSize
	}
	return &Service{
		repo:        repo,
		fileStore:   fileStore,
		maxFileSize: maxFileSize,
		now:         func() time.Time { return time.Now().UTC() },
	}
}

// CreateSubmission validates metadata, writes the file to storage, and persists the record.
func (s *Service) CreateSubmission(
	ctx context.Context,
	studentID string,
	assignmentID string,
	fileName string,
	content io.Reader,
) (Submission, error) {
	studentID = strings.TrimSpace(studentID)
	assignmentID = strings.TrimSpace(assignmentID)
	if studentID == "" {
		return Submission{}, fmt.Errorf("%w: studentId is required", ErrValidation)
	}
	if assignmentID == "" {
		return Submission{}, fmt.Errorf("%w: assignmentId is required", ErrValidation)
	}
	if content == nil {
		return Submission{}, fmt.Errorf("%w: file is required", ErrValidation)
	}

	cleanName := sanitizeFileName(fileName)
	id := uuid.NewString()
	storageKey := id + ".bin"

	size, sha256Hex, err := s.fileStore.Save(ctx, storageKey, content, s.maxFileSize)
	if err != nil {
		return Submission{}, err
	}

	sub := Submission{
		ID:           id,
		StudentID:    studentID,
		AssignmentID: assignmentID,
		FileName:     cleanName,
		FileSize:     size,
		SHA256:       sha256Hex,
		StorageKey:   storageKey,
		CreatedAt:    s.now(),
	}

	if err := s.repo.Save(ctx, sub); err != nil {
		_ = s.fileStore.Delete(storageKey)
		return Submission{}, err
	}
	return sub, nil
}

// GetSubmission retrieves metadata for a single submission.
func (s *Service) GetSubmission(ctx context.Context, id string) (Submission, error) {
	if _, err := uuid.Parse(id); err != nil {
		return Submission{}, fmt.Errorf("%w: invalid submission id", ErrValidation)
	}
	return s.repo.FindByID(ctx, id)
}

// OpenFile retrieves metadata and an open stream for the stored file.
func (s *Service) OpenFile(ctx context.Context, id string) (Submission, io.ReadCloser, error) {
	sub, err := s.GetSubmission(ctx, id)
	if err != nil {
		return Submission{}, nil, err
	}
	rc, err := s.fileStore.Open(sub.StorageKey)
	if err != nil {
		return Submission{}, nil, err
	}
	return sub, rc, nil
}

// ListByAssignment returns all stored submissions for an assignment.
func (s *Service) ListByAssignment(ctx context.Context, assignmentID string) ([]Submission, error) {
	assignmentID = strings.TrimSpace(assignmentID)
	if assignmentID == "" {
		return nil, fmt.Errorf("%w: assignmentId is required", ErrValidation)
	}
	subs, err := s.repo.ListByAssignment(ctx, assignmentID)
	if err != nil {
		return nil, err
	}
	if subs == nil {
		return []Submission{}, nil
	}
	return subs, nil
}

// Ready checks that backing storage dependencies are reachable.
func (s *Service) Ready(ctx context.Context) error {
	return s.repo.Ping(ctx)
}

func sanitizeFileName(name string) string {
	// Normalize both slash styles before taking the base name.
	normalized := strings.ReplaceAll(strings.TrimSpace(name), "\\", "/")
	base := filepath.Base(normalized)
	if base == "" || base == "." || base == "/" || base == ".." {
		return "submission.bin"
	}
	return base
}
