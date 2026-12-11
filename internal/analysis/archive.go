package analysis

import (
	"archive/zip"
	"bytes"
	"fmt"
	"io"
	"path"
	"strings"
)

const (
	maxArchiveEntries     = 2000
	maxSampleBytesPerFile = 64 * 1024        // 64 KB per source file for entry-point scanning
	maxTotalSampleBytes   = 10 * 1024 * 1024 // 10 MB total uncompressed read cap (zip-bomb guard)
)

// ArchiveEntry represents a normalized entry inside a ZIP archive.
type ArchiveEntry struct {
	Path    string
	IsDir   bool
	Size    uint64
	Content string // populated for recognized source files up to maxSampleBytesPerFile
}

// SubmittedFile holds metadata and parsed ZIP contents for heuristic analysis.
type SubmittedFile struct {
	FileName  string
	Size      int64
	HasZipExt bool
	Readable  bool
	ReadError string
	Entries   []ArchiveEntry
}

// ReadArchive inspects raw submission bytes in memory without extracting to disk.
func ReadArchive(fileName string, content []byte) SubmittedFile {
	sf := SubmittedFile{
		FileName:  fileName,
		Size:      int64(len(content)),
		HasZipExt: strings.HasSuffix(strings.ToLower(strings.TrimSpace(fileName)), ".zip"),
	}

	if sf.Size == 0 || !sf.HasZipExt {
		return sf
	}

	reader, err := zip.NewReader(bytes.NewReader(content), sf.Size)
	if err != nil {
		sf.ReadError = err.Error()
		return sf
	}

	if len(reader.File) > maxArchiveEntries {
		sf.ReadError = fmt.Sprintf("archive contains too many entries (%d > %d)", len(reader.File), maxArchiveEntries)
		return sf
	}

	entries := make([]ArchiveEntry, 0, len(reader.File))
	var totalSampled int64

	for _, f := range reader.File {
		normalized := normalizeArchivePath(f.Name)
		if normalized == "" {
			continue
		}

		isDir := f.FileInfo().IsDir() || strings.HasSuffix(f.Name, "/")
		entry := ArchiveEntry{
			Path:  normalized,
			IsDir: isDir,
			Size:  f.UncompressedSize64,
		}

		if !isDir && isSourceCodePath(normalized) && !isIgnoredArtifactPath(normalized) && totalSampled < maxTotalSampleBytes {
			sample, err := readEntrySample(f, maxSampleBytesPerFile)
			if err != nil {
				sf.ReadError = fmt.Sprintf("corrupted entry %s: %v", normalized, err)
				return sf
			}
			totalSampled += int64(len(sample))
			entry.Content = sample
		}

		entries = append(entries, entry)
	}

	sf.Entries = entries
	sf.Readable = true
	return sf
}

func readEntrySample(f *zip.File, limit int64) (string, error) {
	rc, err := f.Open()
	if err != nil {
		return "", err
	}
	defer rc.Close()

	data, err := io.ReadAll(io.LimitReader(rc, limit))
	if err != nil {
		return "", err
	}
	return string(data), nil
}

func normalizeArchivePath(raw string) string {
	p := strings.ReplaceAll(raw, "\\", "/")
	p = strings.TrimPrefix(p, "./")
	p = strings.TrimPrefix(p, "/")
	p = path.Clean(p)
	if p == "." || p == "/" {
		return ""
	}
	return p
}
