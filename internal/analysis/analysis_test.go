package analysis_test

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"vyshbuild/internal/analysis"
)

func buildZip(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, content := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatalf("create zip entry %s: %v", name, err)
		}
		if _, err := w.Write([]byte(content)); err != nil {
			t.Fatalf("write zip entry %s: %v", name, err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatalf("close zip: %v", err)
	}
	return buf.Bytes()
}

func checkStatusByName(results []analysis.CheckResult, name string) analysis.CheckStatus {
	for _, r := range results {
		if r.Name == name {
			return r.Status
		}
	}
	return ""
}

func TestAnalyzerHeuristicScenarios(t *testing.T) {
	analyzer := analysis.NewAnalyzer(analysis.DefaultChecks(analysis.DefaultMaxFileSize))

	tests := []struct {
		name           string
		fileName       string
		content        []byte
		expectedStatus analysis.BuildStatus
		expectedChecks map[string]analysis.CheckStatus
	}{
		{
			name:     "valid Go project passes all checks",
			fileName: "good-project.zip",
			content: buildZip(t, map[string]string{
				"go.mod":      "module demo\n\ngo 1.24\n",
				"cmd/main.go": "package main\nfunc main() {}\n",
				"README.md":   "# Demo\n",
			}),
			expectedStatus: analysis.BuildStatusSuccess,
			expectedChecks: map[string]analysis.CheckStatus{
				"File size":               analysis.CheckStatusPassed,
				"ZIP archive":             analysis.CheckStatusPassed,
				"Build configuration":     analysis.CheckStatusPassed,
				"Source files":            analysis.CheckStatusPassed,
				"Entry point":             analysis.CheckStatusPassed,
				"Generated/IDE artifacts": analysis.CheckStatusPassed,
			},
		},
		{
			name:     "valid project with build and IDE artifacts succeeds with warning",
			fileName: "with-build-output.zip",
			content: buildZip(t, map[string]string{
				"pom.xml":             "<project/>",
				"src/Main.java":       "class Main { public static void main(String[] args) {} }",
				"target/Main.class":   "binary",
				".idea/workspace.xml": "<xml/>",
			}),
			expectedStatus: analysis.BuildStatusSuccess,
			expectedChecks: map[string]analysis.CheckStatus{
				"Build configuration":     analysis.CheckStatusPassed,
				"Source files":            analysis.CheckStatusPassed,
				"Entry point":             analysis.CheckStatusPassed,
				"Generated/IDE artifacts": analysis.CheckStatusWarning,
			},
		},
		{
			name:     "project without main fails entry point check",
			fileName: "no-main.zip",
			content: buildZip(t, map[string]string{
				"go.mod":        "module lib\n",
				"pkg/helper.go": "package pkg\nfunc Add(a, b int) int { return a + b }\n",
			}),
			expectedStatus: analysis.BuildStatusFailed,
			expectedChecks: map[string]analysis.CheckStatus{
				"Build configuration": analysis.CheckStatusPassed,
				"Source files":        analysis.CheckStatusPassed,
				"Entry point":         analysis.CheckStatusFailed,
			},
		},
		{
			name:     "readme-only archive fails build, source, and entry point checks",
			fileName: "readme-only.zip",
			content: buildZip(t, map[string]string{
				"README.md": "# Only readme",
			}),
			expectedStatus: analysis.BuildStatusFailed,
			expectedChecks: map[string]analysis.CheckStatus{
				"ZIP archive":         analysis.CheckStatusPassed,
				"Build configuration": analysis.CheckStatusFailed,
				"Source files":        analysis.CheckStatusFailed,
				"Entry point":         analysis.CheckStatusFailed,
			},
		},
		{
			name:           "empty file fails size check and skips archive checks",
			fileName:       "empty.zip",
			content:        []byte{},
			expectedStatus: analysis.BuildStatusFailed,
			expectedChecks: map[string]analysis.CheckStatus{
				"File size":           analysis.CheckStatusFailed,
				"ZIP archive":         analysis.CheckStatusSkipped,
				"Build configuration": analysis.CheckStatusSkipped,
				"Source files":        analysis.CheckStatusSkipped,
			},
		},
		{
			name:           "corrupted zip fails archive check and skips dependent checks",
			fileName:       "corrupted.zip",
			content:        []byte("this is definitely not a zip archive"),
			expectedStatus: analysis.BuildStatusFailed,
			expectedChecks: map[string]analysis.CheckStatus{
				"File size":           analysis.CheckStatusPassed,
				"ZIP archive":         analysis.CheckStatusFailed,
				"Build configuration": analysis.CheckStatusSkipped,
				"Entry point":         analysis.CheckStatusSkipped,
			},
		},
		{
			name:           "non-zip file fails archive check",
			fileName:       "main.go",
			content:        []byte("package main\nfunc main() {}\n"),
			expectedStatus: analysis.BuildStatusFailed,
			expectedChecks: map[string]analysis.CheckStatus{
				"ZIP archive":  analysis.CheckStatusFailed,
				"Source files": analysis.CheckStatusSkipped,
			},
		},
		{
			name:           "empty valid zip fails archive check",
			fileName:       "zero-entries.zip",
			content:        buildZip(t, map[string]string{}),
			expectedStatus: analysis.BuildStatusFailed,
			expectedChecks: map[string]analysis.CheckStatus{
				"ZIP archive":         analysis.CheckStatusFailed,
				"Build configuration": analysis.CheckStatusSkipped,
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			sf := analysis.ReadArchive(tc.fileName, tc.content)
			results, status, _ := analyzer.Analyze(sf)
			if status != tc.expectedStatus {
				t.Fatalf("expected status %s, got %s (results=%+v)", tc.expectedStatus, status, results)
			}
			for checkName, want := range tc.expectedChecks {
				got := checkStatusByName(results, checkName)
				if got != want {
					t.Errorf("check %q: expected %s, got %s", checkName, want, got)
				}
			}
		})
	}
}

type fakeArtifactClient struct {
	data map[string][]byte
	err  error
}

func (f *fakeArtifactClient) Download(_ context.Context, submissionID string) ([]byte, error) {
	if f.err != nil {
		return nil, f.err
	}
	b, ok := f.data[submissionID]
	if !ok {
		return nil, analysis.ErrArtifactNotFound
	}
	return b, nil
}

type memoryReportRepo struct {
	mu      sync.Mutex
	reports []analysis.BuildReport
	pingErr error
}

func (r *memoryReportRepo) Save(_ context.Context, report analysis.BuildReport) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.reports = append(r.reports, report)
	return nil
}

func (r *memoryReportRepo) FindByID(_ context.Context, id string) (analysis.BuildReport, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, rep := range r.reports {
		if rep.ID == id {
			return rep, nil
		}
	}
	return analysis.BuildReport{}, analysis.ErrNotFound
}

func (r *memoryReportRepo) ListBySubmission(_ context.Context, submissionID string) ([]analysis.BuildReport, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]analysis.BuildReport, 0)
	for i := len(r.reports) - 1; i >= 0; i-- {
		if r.reports[i].SubmissionID == submissionID {
			out = append(out, r.reports[i])
		}
	}
	return out, nil
}

func (r *memoryReportRepo) ListLatestByAssignment(_ context.Context, assignmentID string) ([]analysis.BuildReport, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	seen := make(map[string]bool)
	out := make([]analysis.BuildReport, 0)
	for i := len(r.reports) - 1; i >= 0; i-- {
		rep := r.reports[i]
		if rep.AssignmentID == assignmentID && !seen[rep.SubmissionID] {
			seen[rep.SubmissionID] = true
			out = append(out, rep)
		}
	}
	return out, nil
}

func (r *memoryReportRepo) Ping(_ context.Context) error {
	return r.pingErr
}

func TestAnalysisHTTPEndpointsAndStoringFailure(t *testing.T) {
	subID := "22222222-2222-2222-2222-222222222222"
	goodZip := buildZip(t, map[string]string{
		"go.mod":  "module ok\n",
		"main.go": "package main\nfunc main() {}\n",
	})
	client := &fakeArtifactClient{data: map[string][]byte{subID: goodZip}}
	repo := &memoryReportRepo{}
	svc := analysis.NewService(repo, client, analysis.NewAnalyzer(analysis.DefaultChecks(analysis.DefaultMaxFileSize)))
	h := analysis.NewHandler(svc, slog.New(slog.NewTextHandler(io.Discard, nil)))

	// Trigger analysis -> 201 SUCCESS.
	payload, _ := json.Marshal(analysis.AnalysisRequest{
		SubmissionID: subID,
		StudentID:    "ivanov",
		AssignmentID: "hw-03",
		FileName:     "good.zip",
	})
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/reports", bytes.NewReader(payload)))
	if rec.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d: %s", rec.Code, rec.Body.String())
	}

	var report analysis.BuildReport
	if err := json.Unmarshal(rec.Body.Bytes(), &report); err != nil {
		t.Fatalf("decode report: %v", err)
	}
	if !report.Success || report.Status != analysis.BuildStatusSuccess {
		t.Fatalf("expected green report, got %+v", report)
	}

	// Simulate file-storing outage -> 503 JSON.
	client.err = analysis.ErrStoringUnavailable
	downRec := httptest.NewRecorder()
	h.ServeHTTP(downRec, httptest.NewRequest(http.MethodPost, "/reports", bytes.NewReader(payload)))
	if downRec.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 when storing down, got %d", downRec.Code)
	}

	// Fetch assignment reports -> 200 with 1 report.
	listRec := httptest.NewRecorder()
	h.ServeHTTP(listRec, httptest.NewRequest(http.MethodGet, "/assignments/hw-03/reports", nil))
	if listRec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", listRec.Code)
	}
	var list []analysis.BuildReport
	if err := json.Unmarshal(listRec.Body.Bytes(), &list); err != nil || len(list) != 1 {
		t.Fatalf("expected 1 report in assignment list, got len=%d err=%v", len(list), err)
	}
}

func TestHTTPStoringClientErrorMapping(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/submissions/ok/file":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("zipdata"))
		case "/submissions/missing/file":
			w.WriteHeader(http.StatusNotFound)
		default:
			w.WriteHeader(http.StatusInternalServerError)
		}
	}))
	defer srv.Close()

	client := analysis.NewHTTPStoringClient(srv.URL, 2*time.Second, 1024)

	data, err := client.Download(context.Background(), "ok")
	if err != nil || string(data) != "zipdata" {
		t.Fatalf("expected zipdata, got %q err=%v", string(data), err)
	}

	if _, err := client.Download(context.Background(), "missing"); !errors.Is(err, analysis.ErrArtifactNotFound) {
		t.Fatalf("expected ErrArtifactNotFound, got %v", err)
	}

	if _, err := client.Download(context.Background(), "boom"); !errors.Is(err, analysis.ErrStoringUnavailable) {
		t.Fatalf("expected ErrStoringUnavailable on 500, got %v", err)
	}
}
