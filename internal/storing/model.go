package storing

import (
	"context"
	"errors"
	"io"
	"time"
)

const DefaultMaxFileSize int64 = 20 * 1024 * 1024 // 20 MB

var (
	ErrValidation   = errors.New("validation error")
	ErrNotFound     = errors.New("submission not found")
	ErrFileTooLarge = errors.New("file exceeds maximum allowed size")
	ErrStorage      = errors.New("file storage error")
)

// Submission represents a stored homework submission and its artifact metadata.
type Submission struct {
	ID           string    `json:"id"`
	StudentID    string    `json:"studentId"`
	AssignmentID string    `json:"assignmentId"`
	FileName     string    `json:"fileName"`
	FileSize     int64     `json:"fileSize"`
	SHA256       string    `json:"sha256"`
	StorageKey   string    `json:"-"`
	CreatedAt    time.Time `json:"createdAt"`
}

// Repository persists and retrieves submission metadata.
type Repository interface {
	Save(ctx context.Context, submission Submission) error
	FindByID(ctx context.Context, id string) (Submission, error)
	ListByAssignment(ctx context.Context, assignmentID string) ([]Submission, error)
	Ping(ctx context.Context) error
}

// FileStore persists and retrieves raw submission artifact bytes.
type FileStore interface {
	Save(ctx context.Context, key string, content io.Reader, maxSize int64) (size int64, sha256Hex string, err error)
	Open(key string) (io.ReadCloser, error)
	Delete(key string) error
}
