package storing

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

// LocalFileStore stores artifact files on a local filesystem directory.
type LocalFileStore struct {
	rootDir string
}

// NewLocalFileStore ensures rootDir exists and returns a LocalFileStore.
func NewLocalFileStore(rootDir string) (*LocalFileStore, error) {
	if err := os.MkdirAll(rootDir, 0o755); err != nil {
		return nil, fmt.Errorf("%w: create storage dir: %v", ErrStorage, err)
	}
	return &LocalFileStore{rootDir: rootDir}, nil
}

// Save atomically writes content under key while enforcing maxSize and computing SHA-256.
func (s *LocalFileStore) Save(ctx context.Context, key string, content io.Reader, maxSize int64) (int64, string, error) {
	if err := ctx.Err(); err != nil {
		return 0, "", err
	}
	if key == "" || filepath.Base(key) != key {
		return 0, "", fmt.Errorf("%w: invalid storage key", ErrValidation)
	}

	tmp, err := os.CreateTemp(s.rootDir, "upload-*.tmp")
	if err != nil {
		return 0, "", fmt.Errorf("%w: create temp file: %v", ErrStorage, err)
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()

	hasher := sha256.New()
	limited := io.LimitReader(content, maxSize+1)
	written, err := io.Copy(io.MultiWriter(tmp, hasher), limited)
	if err != nil {
		_ = tmp.Close()
		var maxBytesErr interface{ MaxBytesError() }
		if errors.As(err, &maxBytesErr) {
			return 0, "", ErrFileTooLarge
		}
		return 0, "", fmt.Errorf("%w: write file: %v", ErrStorage, err)
	}

	if written > maxSize {
		_ = tmp.Close()
		return 0, "", fmt.Errorf("%w: limit is %d bytes", ErrFileTooLarge, maxSize)
	}

	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return 0, "", fmt.Errorf("%w: sync file: %v", ErrStorage, err)
	}
	if err := tmp.Close(); err != nil {
		return 0, "", fmt.Errorf("%w: close file: %v", ErrStorage, err)
	}

	finalPath := filepath.Join(s.rootDir, key)
	if err := os.Rename(tmpPath, finalPath); err != nil {
		return 0, "", fmt.Errorf("%w: commit file: %v", ErrStorage, err)
	}
	cleanup = false

	return written, hex.EncodeToString(hasher.Sum(nil)), nil
}

// Open returns a reader for a stored artifact file.
func (s *LocalFileStore) Open(key string) (io.ReadCloser, error) {
	if key == "" || filepath.Base(key) != key {
		return nil, fmt.Errorf("%w: invalid storage key", ErrValidation)
	}
	f, err := os.Open(filepath.Join(s.rootDir, key))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("%w: open file: %v", ErrStorage, err)
	}
	return f, nil
}

// Delete removes a stored artifact file if it exists.
func (s *LocalFileStore) Delete(key string) error {
	if key == "" || filepath.Base(key) != key {
		return nil
	}
	err := os.Remove(filepath.Join(s.rootDir, key))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("%w: delete file: %v", ErrStorage, err)
	}
	return nil
}
