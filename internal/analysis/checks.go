package analysis

import (
	"fmt"
	"path"
	"sort"
	"strings"
)

// DefaultChecks returns the standard heuristic check pipeline for VyshBuild.
func DefaultChecks(maxFileSize int64) []Check {
	if maxFileSize <= 0 {
		maxFileSize = DefaultMaxFileSize
	}
	return []Check{
		FileSizeCheck{MaxSize: maxFileSize},
		ArchiveIntegrityCheck{},
		BuildFileCheck{},
		SourceFilesCheck{},
		EntryPointCheck{},
		JunkFilesCheck{},
	}
}

// FileSizeCheck rejects empty or oversized uploads.
type FileSizeCheck struct {
	MaxSize int64
}

func (FileSizeCheck) Name() string          { return "File size" }
func (FileSizeCheck) RequiresArchive() bool { return false }

func (c FileSizeCheck) Run(file SubmittedFile) CheckResult {
	if file.Size <= 0 {
		return CheckResult{
			Name:    c.Name(),
			Status:  CheckStatusFailed,
			Details: "File is empty (0 bytes)",
		}
	}
	if file.Size > c.MaxSize {
		return CheckResult{
			Name:    c.Name(),
			Status:  CheckStatusFailed,
			Details: fmt.Sprintf("File size %d bytes exceeds limit of %d bytes", file.Size, c.MaxSize),
		}
	}
	return CheckResult{
		Name:    c.Name(),
		Status:  CheckStatusPassed,
		Details: fmt.Sprintf("File size is %d bytes", file.Size),
	}
}

// ArchiveIntegrityCheck verifies that the submission is a non-empty valid ZIP archive.
type ArchiveIntegrityCheck struct{}

func (ArchiveIntegrityCheck) Name() string          { return "ZIP archive" }
func (ArchiveIntegrityCheck) RequiresArchive() bool { return false }

func (c ArchiveIntegrityCheck) Run(file SubmittedFile) CheckResult {
	if file.Size <= 0 {
		return CheckResult{
			Name:    c.Name(),
			Status:  CheckStatusSkipped,
			Details: "Skipped because file is empty",
		}
	}
	if !file.HasZipExt {
		return CheckResult{
			Name:    c.Name(),
			Status:  CheckStatusFailed,
			Details: fmt.Sprintf("Expected a .zip archive, got %q", file.FileName),
		}
	}
	if !file.Readable {
		return CheckResult{
			Name:    c.Name(),
			Status:  CheckStatusFailed,
			Details: fmt.Sprintf("Archive is corrupted or not a valid ZIP: %s", file.ReadError),
		}
	}
	fileCount := countNonDirFiles(file.Entries)
	if fileCount == 0 {
		return CheckResult{
			Name:    c.Name(),
			Status:  CheckStatusFailed,
			Details: "ZIP archive contains no files",
		}
	}
	return CheckResult{
		Name:    c.Name(),
		Status:  CheckStatusPassed,
		Details: fmt.Sprintf("Valid ZIP archive with %d file(s)", fileCount),
	}
}

// BuildFileCheck verifies that the project includes a recognized build or dependency manifest.
type BuildFileCheck struct{}

func (BuildFileCheck) Name() string          { return "Build configuration" }
func (BuildFileCheck) RequiresArchive() bool { return true }

var recognizedBuildFiles = map[string]bool{
	"go.mod":           true,
	"pom.xml":          true,
	"build.gradle":     true,
	"build.gradle.kts": true,
	"cmakelists.txt":   true,
	"makefile":         true,
	"package.json":     true,
	"requirements.txt": true,
	"pyproject.toml":   true,
	"cargo.toml":       true,
	"meson.build":      true,
	"gemfile":          true,
	"composer.json":    true,
}

func (c BuildFileCheck) Run(file SubmittedFile) CheckResult {
	found := make([]string, 0)
	for _, entry := range file.Entries {
		if entry.IsDir || isIgnoredArtifactPath(entry.Path) {
			continue
		}
		base := strings.ToLower(path.Base(entry.Path))
		if recognizedBuildFiles[base] ||
			strings.HasSuffix(base, ".csproj") ||
			strings.HasSuffix(base, ".fsproj") ||
			strings.HasSuffix(base, ".sln") {
			found = append(found, entry.Path)
		}
	}
	sort.Strings(found)
	if len(found) == 0 {
		return CheckResult{
			Name:    c.Name(),
			Status:  CheckStatusFailed,
			Details: "No build configuration file found (e.g., go.mod, pom.xml, build.gradle, *.csproj, CMakeLists.txt, Makefile, package.json)",
		}
	}
	return CheckResult{
		Name:    c.Name(),
		Status:  CheckStatusPassed,
		Details: "Found build file(s): " + summarizeList(found, 5),
	}
}

// SourceFilesCheck ensures the archive contains actual source files rather than only docs.
type SourceFilesCheck struct{}

func (SourceFilesCheck) Name() string          { return "Source files" }
func (SourceFilesCheck) RequiresArchive() bool { return true }

func (c SourceFilesCheck) Run(file SubmittedFile) CheckResult {
	count := 0
	for _, entry := range file.Entries {
		if entry.IsDir || isIgnoredArtifactPath(entry.Path) {
			continue
		}
		if isSourceCodePath(entry.Path) {
			count++
		}
	}
	if count == 0 {
		return CheckResult{
			Name:    c.Name(),
			Status:  CheckStatusFailed,
			Details: "No source code files found in archive",
		}
	}
	return CheckResult{
		Name:    c.Name(),
		Status:  CheckStatusPassed,
		Details: fmt.Sprintf("Found %d source file(s)", count),
	}
}

// EntryPointCheck looks for an executable entry point such as main().
type EntryPointCheck struct{}

func (EntryPointCheck) Name() string          { return "Entry point" }
func (EntryPointCheck) RequiresArchive() bool { return true }

func (c EntryPointCheck) Run(file SubmittedFile) CheckResult {
	matches := make([]string, 0)
	for _, entry := range file.Entries {
		if entry.IsDir || isIgnoredArtifactPath(entry.Path) || !isSourceCodePath(entry.Path) {
			continue
		}
		if isLikelyTestFile(entry.Path) {
			continue
		}
		if hasEntryPoint(entry) {
			matches = append(matches, entry.Path)
		}
	}
	sort.Strings(matches)
	if len(matches) == 0 {
		return CheckResult{
			Name:    c.Name(),
			Status:  CheckStatusFailed,
			Details: "No application entry point (e.g., main function or Program.cs) detected",
		}
	}
	return CheckResult{
		Name:    c.Name(),
		Status:  CheckStatusPassed,
		Details: "Entry point detected in " + matches[0],
	}
}

// JunkFilesCheck warns when IDE metadata or build output folders are bundled in the archive.
type JunkFilesCheck struct{}

func (JunkFilesCheck) Name() string          { return "Generated/IDE artifacts" }
func (JunkFilesCheck) RequiresArchive() bool { return true }

var junkDirNames = map[string]bool{
	"node_modules": true,
	"build":        true,
	"target":       true,
	"bin":          true,
	"obj":          true,
	".idea":        true,
	".vscode":      true,
	"__pycache__":  true,
	".gradle":      true,
	"__macosx":     true,
}

func (c JunkFilesCheck) Run(file SubmittedFile) CheckResult {
	seen := make(map[string]struct{})
	for _, entry := range file.Entries {
		segments := strings.Split(entry.Path, "/")
		for _, seg := range segments {
			lower := strings.ToLower(seg)
			if junkDirNames[lower] {
				seen[seg+"/"] = struct{}{}
				break
			}
		}
		base := strings.ToLower(path.Base(entry.Path))
		if base == ".ds_store" ||
			strings.HasSuffix(base, ".class") ||
			strings.HasSuffix(base, ".exe") ||
			strings.HasSuffix(base, ".dll") {
			seen[path.Base(entry.Path)] = struct{}{}
		}
	}

	if len(seen) == 0 {
		return CheckResult{
			Name:    c.Name(),
			Status:  CheckStatusPassed,
			Details: "No unwanted build or IDE artifacts detected",
		}
	}

	items := make([]string, 0, len(seen))
	for k := range seen {
		items = append(items, k)
	}
	sort.Strings(items)
	return CheckResult{
		Name:    c.Name(),
		Status:  CheckStatusWarning,
		Details: "Archive contains generated or IDE artifacts: " + summarizeList(items, 5),
	}
}

var sourceExtensions = map[string]bool{
	".go":    true,
	".java":  true,
	".kt":    true,
	".cs":    true,
	".fs":    true,
	".cpp":   true,
	".cc":    true,
	".cxx":   true,
	".c":     true,
	".h":     true,
	".hpp":   true,
	".py":    true,
	".js":    true,
	".jsx":   true,
	".ts":    true,
	".tsx":   true,
	".rs":    true,
	".swift": true,
	".rb":    true,
	".php":   true,
}

func isSourceCodePath(p string) bool {
	lower := strings.ToLower(p)
	if strings.HasSuffix(lower, ".gradle.kts") {
		return false
	}
	ext := strings.ToLower(path.Ext(lower))
	return sourceExtensions[ext]
}

func isIgnoredArtifactPath(p string) bool {
	for _, seg := range strings.Split(p, "/") {
		lower := strings.ToLower(seg)
		if junkDirNames[lower] || lower == ".git" {
			return true
		}
	}
	return false
}

func isLikelyTestFile(p string) bool {
	lower := strings.ToLower(p)
	base := path.Base(lower)
	return strings.HasSuffix(base, "_test.go") ||
		strings.Contains(lower, "/test/") ||
		strings.Contains(lower, "/tests/") ||
		strings.HasPrefix(lower, "test/") ||
		strings.HasPrefix(lower, "tests/")
}

func hasEntryPoint(entry ArchiveEntry) bool {
	ext := strings.ToLower(path.Ext(entry.Path))
	base := strings.ToLower(path.Base(entry.Path))
	content := entry.Content

	switch ext {
	case ".go":
		return strings.Contains(content, "func main(")
	case ".java":
		return strings.Contains(content, "static void main(") || strings.Contains(content, "void main(")
	case ".kt":
		return strings.Contains(content, "fun main(")
	case ".cs":
		if strings.Contains(content, "static void Main(") ||
			strings.Contains(content, "static async Task Main(") ||
			strings.Contains(content, "static int Main(") ||
			strings.Contains(content, "static Task Main(") {
			return true
		}
		return base == "program.cs" && strings.TrimSpace(content) != ""
	case ".c", ".cpp", ".cc", ".cxx":
		return strings.Contains(content, "int main(") || strings.Contains(content, "void main(")
	case ".rs":
		return strings.Contains(content, "fn main(")
	case ".py":
		return strings.Contains(content, "__name__ == \"__main__\"") ||
			strings.Contains(content, "__name__ == '__main__'") ||
			strings.Contains(content, "def main(")
	case ".js", ".ts":
		return base == "index.js" || base == "index.ts" ||
			base == "main.js" || base == "main.ts" ||
			base == "app.js" || base == "app.ts" ||
			base == "server.js" || base == "server.ts"
	default:
		return false
	}
}

func countNonDirFiles(entries []ArchiveEntry) int {
	n := 0
	for _, e := range entries {
		if !e.IsDir && !isIgnoredArtifactPath(e.Path) {
			n++
		}
	}
	return n
}

func summarizeList(items []string, limit int) string {
	if len(items) <= limit {
		return strings.Join(items, ", ")
	}
	return fmt.Sprintf("%s (+%d more)", strings.Join(items[:limit], ", "), len(items)-limit)
}
