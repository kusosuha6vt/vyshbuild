package gateway

import (
	"context"
	"fmt"
	"io"
	"time"
)

const DefaultMaxFileSize int64 = 20 * 1024 * 1024 // 20 MB

// Submission mirrors the public submission metadata contract from file-storing.
type Submission struct {
	ID           string    `json:"id"`
	StudentID    string    `json:"studentId"`
	AssignmentID string    `json:"assignmentId"`
	FileName     string    `json:"fileName"`
	FileSize     int64     `json:"fileSize"`
	SHA256       string    `json:"sha256"`
	CreatedAt    time.Time `json:"createdAt"`
}

// CheckResult mirrors a single heuristic check result from file-analysis.
type CheckResult struct {
	Name    string `json:"name"`
	Status  string `json:"status"`
	Details string `json:"details"`
}

// BuildReport mirrors the build report contract from file-analysis.
type BuildReport struct {
	ID           string        `json:"id"`
	SubmissionID string        `json:"submissionId"`
	StudentID    string        `json:"studentId"`
	AssignmentID string        `json:"assignmentId"`
	FileName     string        `json:"fileName"`
	Status       string        `json:"status"`
	Success      bool          `json:"success"`
	Summary      string        `json:"summary"`
	Checks       []CheckResult `json:"checks"`
	CreatedAt    time.Time     `json:"createdAt"`
}

// HasWarnings returns true when any check produced a WARNING status.
func (r BuildReport) HasWarnings() bool {
	for _, c := range r.Checks {
		if c.Status == "WARNING" {
			return true
		}
	}
	return false
}

// SubmissionResult combines submission metadata with its latest build report.
type SubmissionResult struct {
	Submission Submission   `json:"submission"`
	Report     *BuildReport `json:"report"`
}

// AssignmentSummary aggregates build reports for an assignment.
type AssignmentSummary struct {
	AssignmentID string        `json:"assignmentId"`
	Total        int           `json:"total"`
	Passed       int           `json:"passed"`
	Failed       int           `json:"failed"`
	Reports      []BuildReport `json:"reports"`
}

// AnalysisRequest is sent from Gateway to file-analysis to trigger analysis.
type AnalysisRequest struct {
	SubmissionID string `json:"submissionId"`
	StudentID    string `json:"studentId"`
	AssignmentID string `json:"assignmentId"`
	FileName     string `json:"fileName"`
}

// FileDownload carries a streamed file response from file-storing.
type FileDownload struct {
	FileName      string
	ContentType   string
	ContentLength string
	Body          io.ReadCloser
}

// ValidationError indicates an invalid client request at the gateway boundary.
type ValidationError struct {
	Message string
}

func (e *ValidationError) Error() string { return e.Message }

// ServiceUnavailableError indicates a downstream service cannot be reached or failed with 5xx.
type ServiceUnavailableError struct {
	Service       string
	Message       string
	SubmissionID  string
	RetryEndpoint string
}

func (e *ServiceUnavailableError) Error() string { return e.Message }

// DownstreamError forwards a 4xx client error from a downstream service.
type DownstreamError struct {
	Service    string
	StatusCode int
	Code       string
	Message    string
}

func (e *DownstreamError) Error() string {
	return fmt.Sprintf("%s returned %d: %s", e.Service, e.StatusCode, e.Message)
}

// StoringClient communicates synchronously with the File Storing Service.
type StoringClient interface {
	Upload(ctx context.Context, studentID, assignmentID, fileName string, content io.Reader) (Submission, error)
	GetSubmission(ctx context.Context, id string) (Submission, error)
	DownloadFile(ctx context.Context, id string) (FileDownload, error)
	Health(ctx context.Context) error
}

// AnalysisClient communicates synchronously with the File Analysis Service.
type AnalysisClient interface {
	Analyze(ctx context.Context, req AnalysisRequest) (BuildReport, error)
	ListBySubmission(ctx context.Context, submissionID string) ([]BuildReport, error)
	ListByAssignment(ctx context.Context, assignmentID string) ([]BuildReport, error)
	Health(ctx context.Context) error
}
