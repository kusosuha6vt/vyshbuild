package gateway

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"
)

// Service orchestrates synchronous calls between File Storing and File Analysis.
type Service struct {
	storing  StoringClient
	analysis AnalysisClient
}

// NewService constructs a stateless Gateway orchestration service.
func NewService(storing StoringClient, analysis AnalysisClient) *Service {
	return &Service{
		storing:  storing,
		analysis: analysis,
	}
}

// Submit saves a submission artifact in file-storing and synchronously triggers file-analysis.
func (s *Service) Submit(
	ctx context.Context,
	studentID string,
	assignmentID string,
	fileName string,
	content io.Reader,
) (SubmissionResult, error) {
	studentID = strings.TrimSpace(studentID)
	assignmentID = strings.TrimSpace(assignmentID)
	if studentID == "" {
		return SubmissionResult{}, &ValidationError{Message: "studentId is required"}
	}
	if assignmentID == "" {
		return SubmissionResult{}, &ValidationError{Message: "assignmentId is required"}
	}
	if content == nil {
		return SubmissionResult{}, &ValidationError{Message: "file is required"}
	}

	sub, err := s.storing.Upload(ctx, studentID, assignmentID, fileName, content)
	if err != nil {
		return SubmissionResult{}, err
	}

	report, err := s.analysis.Analyze(ctx, AnalysisRequest{
		SubmissionID: sub.ID,
		StudentID:    sub.StudentID,
		AssignmentID: sub.AssignmentID,
		FileName:     sub.FileName,
	})
	if err != nil {
		retryPath := fmt.Sprintf("POST /submissions/%s/analysis", sub.ID)
		var unavail *ServiceUnavailableError
		if errors.As(err, &unavail) {
			return SubmissionResult{}, &ServiceUnavailableError{
				Service: unavail.Service,
				Message: fmt.Sprintf(
					"Submission %s was stored, but build analysis could not be completed: %s. Retry via %s",
					sub.ID, unavail.Message, retryPath,
				),
				SubmissionID:  sub.ID,
				RetryEndpoint: retryPath,
			}
		}
		return SubmissionResult{}, err
	}

	return SubmissionResult{
		Submission: sub,
		Report:     &report,
	}, nil
}

// GetSubmission retrieves submission metadata along with its latest build report.
func (s *Service) GetSubmission(ctx context.Context, id string) (SubmissionResult, error) {
	sub, err := s.storing.GetSubmission(ctx, id)
	if err != nil {
		return SubmissionResult{}, err
	}

	reports, err := s.analysis.ListBySubmission(ctx, id)
	if err != nil {
		return SubmissionResult{}, err
	}

	var latest *BuildReport
	if len(reports) > 0 {
		r := reports[0]
		latest = &r
	}
	return SubmissionResult{
		Submission: sub,
		Report:     latest,
	}, nil
}

// Reanalyze triggers a fresh build analysis for an already stored submission.
func (s *Service) Reanalyze(ctx context.Context, id string) (BuildReport, error) {
	sub, err := s.storing.GetSubmission(ctx, id)
	if err != nil {
		return BuildReport{}, err
	}
	return s.analysis.Analyze(ctx, AnalysisRequest{
		SubmissionID: sub.ID,
		StudentID:    sub.StudentID,
		AssignmentID: sub.AssignmentID,
		FileName:     sub.FileName,
	})
}

// DownloadFile proxies the artifact binary stream from file-storing.
func (s *Service) DownloadFile(ctx context.Context, id string) (FileDownload, error) {
	return s.storing.DownloadFile(ctx, id)
}

// GetAssignmentSummary returns teacher analytics for all latest submission reports of an assignment.
func (s *Service) GetAssignmentSummary(ctx context.Context, assignmentID string) (AssignmentSummary, error) {
	assignmentID = strings.TrimSpace(assignmentID)
	if assignmentID == "" {
		return AssignmentSummary{}, &ValidationError{Message: "assignmentId is required"}
	}

	reports, err := s.analysis.ListByAssignment(ctx, assignmentID)
	if err != nil {
		return AssignmentSummary{}, err
	}

	passed := 0
	for _, r := range reports {
		if r.Success {
			passed++
		}
	}

	return AssignmentSummary{
		AssignmentID: assignmentID,
		Total:        len(reports),
		Passed:       passed,
		Failed:       len(reports) - passed,
		Reports:      reports,
	}, nil
}

// HealthStatus summarizes gateway availability and downstream service readiness.
type HealthStatus struct {
	Status   string            `json:"status"`
	Service  string            `json:"service"`
	Services map[string]string `json:"services"`
}

// Health probes downstream services with a short timeout and returns combined status.
func (s *Service) Health(ctx context.Context) HealthStatus {
	probeCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()

	storingState := "up"
	if err := s.storing.Health(probeCtx); err != nil {
		storingState = "down"
	}

	analysisState := "up"
	if err := s.analysis.Health(probeCtx); err != nil {
		analysisState = "down"
	}

	overall := "ok"
	if storingState != "up" || analysisState != "up" {
		overall = "degraded"
	}

	return HealthStatus{
		Status:  overall,
		Service: "gateway",
		Services: map[string]string{
			"file-storing":  storingState,
			"file-analysis": analysisState,
		},
	}
}
