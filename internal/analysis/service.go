package analysis

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
)

// Service orchestrates artifact fetching, heuristic analysis, and report persistence.
type Service struct {
	repo           Repository
	artifactClient ArtifactClient
	analyzer       *Analyzer
	now            func() time.Time
}

// NewService constructs an analysis Service with explicit dependencies.
func NewService(repo Repository, artifactClient ArtifactClient, analyzer *Analyzer) *Service {
	return &Service{
		repo:           repo,
		artifactClient: artifactClient,
		analyzer:       analyzer,
		now:            func() time.Time { return time.Now().UTC() },
	}
}

// Analyze downloads the submission artifact, runs checks, and persists the build report.
func (s *Service) Analyze(ctx context.Context, req AnalysisRequest) (BuildReport, error) {
	req.SubmissionID = strings.TrimSpace(req.SubmissionID)
	req.StudentID = strings.TrimSpace(req.StudentID)
	req.AssignmentID = strings.TrimSpace(req.AssignmentID)
	req.FileName = strings.TrimSpace(req.FileName)

	if _, err := uuid.Parse(req.SubmissionID); err != nil {
		return BuildReport{}, fmt.Errorf("%w: valid submissionId UUID is required", ErrValidation)
	}
	if req.StudentID == "" {
		return BuildReport{}, fmt.Errorf("%w: studentId is required", ErrValidation)
	}
	if req.AssignmentID == "" {
		return BuildReport{}, fmt.Errorf("%w: assignmentId is required", ErrValidation)
	}
	if req.FileName == "" {
		req.FileName = "submission.bin"
	}

	raw, err := s.artifactClient.Download(ctx, req.SubmissionID)
	if err != nil {
		return BuildReport{}, err
	}

	submitted := ReadArchive(req.FileName, raw)
	checks, status, summary := s.analyzer.Analyze(submitted)

	report := BuildReport{
		ID:           uuid.NewString(),
		SubmissionID: req.SubmissionID,
		StudentID:    req.StudentID,
		AssignmentID: req.AssignmentID,
		FileName:     req.FileName,
		Status:       status,
		Success:      status == BuildStatusSuccess,
		Summary:      summary,
		Checks:       checks,
		CreatedAt:    s.now(),
	}

	if err := s.repo.Save(ctx, report); err != nil {
		return BuildReport{}, err
	}
	return report, nil
}

// GetReport retrieves a build report by ID.
func (s *Service) GetReport(ctx context.Context, id string) (BuildReport, error) {
	if _, err := uuid.Parse(id); err != nil {
		return BuildReport{}, fmt.Errorf("%w: invalid report id", ErrValidation)
	}
	return s.repo.FindByID(ctx, id)
}

// ListBySubmission returns all build reports for a submission ordered newest first.
func (s *Service) ListBySubmission(ctx context.Context, submissionID string) ([]BuildReport, error) {
	if _, err := uuid.Parse(submissionID); err != nil {
		return nil, fmt.Errorf("%w: invalid submission id", ErrValidation)
	}
	reports, err := s.repo.ListBySubmission(ctx, submissionID)
	if err != nil {
		return nil, err
	}
	if reports == nil {
		return []BuildReport{}, nil
	}
	return reports, nil
}

// ListLatestByAssignment returns the latest report per submission for an assignment.
func (s *Service) ListLatestByAssignment(ctx context.Context, assignmentID string) ([]BuildReport, error) {
	assignmentID = strings.TrimSpace(assignmentID)
	if assignmentID == "" {
		return nil, fmt.Errorf("%w: assignmentId is required", ErrValidation)
	}
	reports, err := s.repo.ListLatestByAssignment(ctx, assignmentID)
	if err != nil {
		return nil, err
	}
	if reports == nil {
		return []BuildReport{}, nil
	}
	return reports, nil
}

// Ready checks that backing storage dependencies are reachable.
func (s *Service) Ready(ctx context.Context) error {
	return s.repo.Ping(ctx)
}
