package analysis

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
)

const analysisSchemaSQL = `
CREATE TABLE IF NOT EXISTS build_reports (
	id            UUID PRIMARY KEY,
	submission_id UUID NOT NULL,
	student_id    TEXT NOT NULL,
	assignment_id TEXT NOT NULL,
	file_name     TEXT NOT NULL,
	status        TEXT NOT NULL CHECK (status IN ('SUCCESS', 'FAILED')),
	success       BOOLEAN NOT NULL,
	summary       TEXT NOT NULL,
	checks        JSONB NOT NULL,
	created_at    TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_build_reports_submission_id
	ON build_reports (submission_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_build_reports_assignment_id
	ON build_reports (assignment_id, created_at DESC);
`

// PostgresRepository stores build reports in PostgreSQL.
type PostgresRepository struct {
	db *sql.DB
}

// NewPostgresRepository wraps an initialized *sql.DB handle.
func NewPostgresRepository(db *sql.DB) *PostgresRepository {
	return &PostgresRepository{db: db}
}

// Migrate creates the build_reports table and indexes if missing.
func (r *PostgresRepository) Migrate(ctx context.Context) error {
	if _, err := r.db.ExecContext(ctx, analysisSchemaSQL); err != nil {
		return fmt.Errorf("migrate analysis schema: %w", err)
	}
	return nil
}

// Ping verifies database connectivity.
func (r *PostgresRepository) Ping(ctx context.Context) error {
	return r.db.PingContext(ctx)
}

// Save inserts a newly created BuildReport.
func (r *PostgresRepository) Save(ctx context.Context, report BuildReport) error {
	checksJSON, err := json.Marshal(report.Checks)
	if err != nil {
		return fmt.Errorf("marshal checks: %w", err)
	}

	const query = `
		INSERT INTO build_reports
			(id, submission_id, student_id, assignment_id, file_name, status, success, summary, checks, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
	`
	_, err = r.db.ExecContext(ctx, query,
		report.ID,
		report.SubmissionID,
		report.StudentID,
		report.AssignmentID,
		report.FileName,
		string(report.Status),
		report.Success,
		report.Summary,
		checksJSON,
		report.CreatedAt,
	)
	if err != nil {
		return fmt.Errorf("insert build report: %w", err)
	}
	return nil
}

// FindByID fetches a single build report by its UUID.
func (r *PostgresRepository) FindByID(ctx context.Context, id string) (BuildReport, error) {
	const query = `
		SELECT id, submission_id, student_id, assignment_id, file_name, status, success, summary, checks, created_at
		FROM build_reports
		WHERE id = $1
	`
	report, err := scanReport(r.db.QueryRowContext(ctx, query, id))
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return BuildReport{}, ErrNotFound
		}
		return BuildReport{}, fmt.Errorf("find build report: %w", err)
	}
	return report, nil
}

// ListBySubmission returns all build reports for a submission ordered newest first.
func (r *PostgresRepository) ListBySubmission(ctx context.Context, submissionID string) ([]BuildReport, error) {
	const query = `
		SELECT id, submission_id, student_id, assignment_id, file_name, status, success, summary, checks, created_at
		FROM build_reports
		WHERE submission_id = $1
		ORDER BY created_at DESC, id DESC
	`
	return r.queryReports(ctx, query, submissionID)
}

// ListLatestByAssignment returns the newest build report for each submission of an assignment.
func (r *PostgresRepository) ListLatestByAssignment(ctx context.Context, assignmentID string) ([]BuildReport, error) {
	const query = `
		SELECT id, submission_id, student_id, assignment_id, file_name, status, success, summary, checks, created_at
		FROM (
			SELECT DISTINCT ON (submission_id)
				id, submission_id, student_id, assignment_id, file_name, status, success, summary, checks, created_at
			FROM build_reports
			WHERE assignment_id = $1
			ORDER BY submission_id, created_at DESC, id DESC
		) latest
		ORDER BY created_at DESC, id DESC
	`
	return r.queryReports(ctx, query, assignmentID)
}

func (r *PostgresRepository) queryReports(ctx context.Context, query string, arg any) ([]BuildReport, error) {
	rows, err := r.db.QueryContext(ctx, query, arg)
	if err != nil {
		return nil, fmt.Errorf("query build reports: %w", err)
	}
	defer rows.Close()

	reports := make([]BuildReport, 0)
	for rows.Next() {
		report, err := scanReport(rows)
		if err != nil {
			return nil, fmt.Errorf("scan build report: %w", err)
		}
		reports = append(reports, report)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate build reports: %w", err)
	}
	return reports, nil
}

type rowScanner interface {
	Scan(dest ...any) error
}

func scanReport(s rowScanner) (BuildReport, error) {
	var (
		report     BuildReport
		statusRaw  string
		checksJSON []byte
	)
	err := s.Scan(
		&report.ID,
		&report.SubmissionID,
		&report.StudentID,
		&report.AssignmentID,
		&report.FileName,
		&statusRaw,
		&report.Success,
		&report.Summary,
		&checksJSON,
		&report.CreatedAt,
	)
	if err != nil {
		return BuildReport{}, err
	}
	report.Status = BuildStatus(statusRaw)
	if err := json.Unmarshal(checksJSON, &report.Checks); err != nil {
		return BuildReport{}, fmt.Errorf("unmarshal checks: %w", err)
	}
	if report.Checks == nil {
		report.Checks = []CheckResult{}
	}
	return report, nil
}
