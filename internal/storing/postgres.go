package storing

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

const storingSchemaSQL = `
CREATE TABLE IF NOT EXISTS submissions (
	id            UUID PRIMARY KEY,
	student_id    TEXT NOT NULL,
	assignment_id TEXT NOT NULL,
	file_name     TEXT NOT NULL,
	file_size     BIGINT NOT NULL CHECK (file_size >= 0),
	sha256        TEXT NOT NULL,
	storage_key   TEXT NOT NULL,
	created_at    TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_submissions_assignment_id
	ON submissions (assignment_id, created_at DESC);
`

// PostgresRepository stores submission metadata in PostgreSQL.
type PostgresRepository struct {
	db *sql.DB
}

// NewPostgresRepository wraps an initialized *sql.DB handle.
func NewPostgresRepository(db *sql.DB) *PostgresRepository {
	return &PostgresRepository{db: db}
}

// Migrate creates the submissions table and index if they do not exist.
func (r *PostgresRepository) Migrate(ctx context.Context) error {
	if _, err := r.db.ExecContext(ctx, storingSchemaSQL); err != nil {
		return fmt.Errorf("migrate storing schema: %w", err)
	}
	return nil
}

// Ping verifies database connectivity.
func (r *PostgresRepository) Ping(ctx context.Context) error {
	return r.db.PingContext(ctx)
}

// Save inserts a new submission record.
func (r *PostgresRepository) Save(ctx context.Context, sub Submission) error {
	const query = `
		INSERT INTO submissions (id, student_id, assignment_id, file_name, file_size, sha256, storage_key, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
	`
	_, err := r.db.ExecContext(ctx, query,
		sub.ID,
		sub.StudentID,
		sub.AssignmentID,
		sub.FileName,
		sub.FileSize,
		sub.SHA256,
		sub.StorageKey,
		sub.CreatedAt,
	)
	if err != nil {
		return fmt.Errorf("insert submission: %w", err)
	}
	return nil
}

// FindByID fetches a submission by its UUID.
func (r *PostgresRepository) FindByID(ctx context.Context, id string) (Submission, error) {
	const query = `
		SELECT id, student_id, assignment_id, file_name, file_size, sha256, storage_key, created_at
		FROM submissions
		WHERE id = $1
	`
	var sub Submission
	err := r.db.QueryRowContext(ctx, query, id).Scan(
		&sub.ID,
		&sub.StudentID,
		&sub.AssignmentID,
		&sub.FileName,
		&sub.FileSize,
		&sub.SHA256,
		&sub.StorageKey,
		&sub.CreatedAt,
	)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return Submission{}, ErrNotFound
		}
		return Submission{}, fmt.Errorf("find submission: %w", err)
	}
	return sub, nil
}

// ListByAssignment returns all submissions for an assignment ordered newest first.
func (r *PostgresRepository) ListByAssignment(ctx context.Context, assignmentID string) ([]Submission, error) {
	const query = `
		SELECT id, student_id, assignment_id, file_name, file_size, sha256, storage_key, created_at
		FROM submissions
		WHERE assignment_id = $1
		ORDER BY created_at DESC, id DESC
	`
	rows, err := r.db.QueryContext(ctx, query, assignmentID)
	if err != nil {
		return nil, fmt.Errorf("list submissions: %w", err)
	}
	defer rows.Close()

	result := make([]Submission, 0)
	for rows.Next() {
		var sub Submission
		if err := rows.Scan(
			&sub.ID,
			&sub.StudentID,
			&sub.AssignmentID,
			&sub.FileName,
			&sub.FileSize,
			&sub.SHA256,
			&sub.StorageKey,
			&sub.CreatedAt,
		); err != nil {
			return nil, fmt.Errorf("scan submission: %w", err)
		}
		result = append(result, sub)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate submissions: %w", err)
	}
	return result, nil
}
