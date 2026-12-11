package analysis

import (
	"context"
	"errors"
	"time"
)

const DefaultMaxFileSize int64 = 20 * 1024 * 1024 // 20 MB

type BuildStatus string

const (
	BuildStatusSuccess BuildStatus = "SUCCESS"
	BuildStatusFailed  BuildStatus = "FAILED"
)

type CheckStatus string

const (
	CheckStatusPassed  CheckStatus = "PASSED"
	CheckStatusWarning CheckStatus = "WARNING"
	CheckStatusFailed  CheckStatus = "FAILED"
	CheckStatusSkipped CheckStatus = "SKIPPED"
)

var (
	ErrValidation         = errors.New("validation error")
	ErrNotFound           = errors.New("report not found")
	ErrArtifactNotFound   = errors.New("submission artifact not found")
	ErrStoringUnavailable = errors.New("file storing service is unavailable")
)

// AnalysisRequest is the input payload sent to trigger build analysis.
type AnalysisRequest struct {
	SubmissionID string `json:"submissionId"`
	StudentID    string `json:"studentId"`
	AssignmentID string `json:"assignmentId"`
	FileName     string `json:"fileName"`
}

// CheckResult describes the outcome of a single heuristic check.
type CheckResult struct {
	Name    string      `json:"name"`
	Status  CheckStatus `json:"status"`
	Details string      `json:"details"`
}

// BuildReport represents the persisted outcome of analyzing a submission.
type BuildReport struct {
	ID           string        `json:"id"`
	SubmissionID string        `json:"submissionId"`
	StudentID    string        `json:"studentId"`
	AssignmentID string        `json:"assignmentId"`
	FileName     string        `json:"fileName"`
	Status       BuildStatus   `json:"status"`
	Success      bool          `json:"success"`
	Summary      string        `json:"summary"`
	Checks       []CheckResult `json:"checks"`
	CreatedAt    time.Time     `json:"createdAt"`
}

// ArtifactClient fetches raw submission bytes from the File Storing Service.
type ArtifactClient interface {
	Download(ctx context.Context, submissionID string) ([]byte, error)
}

// Repository persists and queries build reports.
type Repository interface {
	Save(ctx context.Context, report BuildReport) error
	FindByID(ctx context.Context, id string) (BuildReport, error)
	ListBySubmission(ctx context.Context, submissionID string) ([]BuildReport, error)
	ListLatestByAssignment(ctx context.Context, assignmentID string) ([]BuildReport, error)
	Ping(ctx context.Context) error
}
