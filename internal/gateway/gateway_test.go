package gateway_test

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"vyshbuild/internal/analysis"
	"vyshbuild/internal/gateway"
	"vyshbuild/internal/httpx"
	"vyshbuild/internal/storing"
)

type inMemoryStoringRepo struct {
	mu    sync.Mutex
	items map[string]storing.Submission
}

func (r *inMemoryStoringRepo) Save(_ context.Context, s storing.Submission) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.items[s.ID] = s
	return nil
}

func (r *inMemoryStoringRepo) FindByID(_ context.Context, id string) (storing.Submission, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	s, ok := r.items[id]
	if !ok {
		return storing.Submission{}, storing.ErrNotFound
	}
	return s, nil
}

func (r *inMemoryStoringRepo) ListByAssignment(_ context.Context, assignmentID string) ([]storing.Submission, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]storing.Submission, 0)
	for _, s := range r.items {
		if s.AssignmentID == assignmentID {
			out = append(out, s)
		}
	}
	return out, nil
}

func (r *inMemoryStoringRepo) Ping(_ context.Context) error { return nil }

type inMemoryAnalysisRepo struct {
	mu      sync.Mutex
	reports []analysis.BuildReport
}

func (r *inMemoryAnalysisRepo) Save(_ context.Context, rep analysis.BuildReport) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.reports = append(r.reports, rep)
	return nil
}

func (r *inMemoryAnalysisRepo) FindByID(_ context.Context, id string) (analysis.BuildReport, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, rep := range r.reports {
		if rep.ID == id {
			return rep, nil
		}
	}
	return analysis.BuildReport{}, analysis.ErrNotFound
}

func (r *inMemoryAnalysisRepo) ListBySubmission(_ context.Context, submissionID string) ([]analysis.BuildReport, error) {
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

func (r *inMemoryAnalysisRepo) ListLatestByAssignment(_ context.Context, assignmentID string) ([]analysis.BuildReport, error) {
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

func (r *inMemoryAnalysisRepo) Ping(_ context.Context) error { return nil }

func makeZipBytes(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, body := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatalf("zip create: %v", err)
		}
		_, _ = w.Write([]byte(body))
	}
	_ = zw.Close()
	return buf.Bytes()
}

func makeMultipartSubmission(t *testing.T, studentID, assignmentID, fileName string, content []byte) (*bytes.Buffer, string) {
	t.Helper()
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	if studentID != "" {
		_ = mw.WriteField("studentId", studentID)
	}
	if assignmentID != "" {
		_ = mw.WriteField("assignmentId", assignmentID)
	}
	if fileName != "" {
		part, _ := mw.CreateFormFile("file", fileName)
		_, _ = part.Write(content)
	}
	_ = mw.Close()
	return &body, mw.FormDataContentType()
}

type testCluster struct {
	storingSrv  *httptest.Server
	analysisSrv *httptest.Server
	gatewayH    http.Handler
}

func startTestCluster(t *testing.T) *testCluster {
	t.Helper()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))

	fs, err := storing.NewLocalFileStore(t.TempDir())
	if err != nil {
		t.Fatalf("file store: %v", err)
	}
	storingRepo := &inMemoryStoringRepo{items: make(map[string]storing.Submission)}
	storingSvc := storing.NewService(storingRepo, fs, storing.DefaultMaxFileSize)
	storingSrv := httptest.NewServer(storing.NewHandler(storingSvc, storing.DefaultMaxFileSize, logger))
	t.Cleanup(storingSrv.Close)

	analysisRepo := &inMemoryAnalysisRepo{}
	storingClient := analysis.NewHTTPStoringClient(storingSrv.URL, 5*time.Second, analysis.DefaultMaxFileSize)
	analysisSvc := analysis.NewService(analysisRepo, storingClient, analysis.NewAnalyzer(analysis.DefaultChecks(analysis.DefaultMaxFileSize)))
	analysisSrv := httptest.NewServer(analysis.NewHandler(analysisSvc, logger))
	t.Cleanup(analysisSrv.Close)

	gwSvc := gateway.NewService(
		gateway.NewHTTPStoringClient(storingSrv.URL, 5*time.Second),
		gateway.NewHTTPAnalysisClient(analysisSrv.URL, 5*time.Second),
	)
	gwHandler := gateway.NewHandler(gwSvc, gateway.DefaultMaxFileSize, logger)

	return &testCluster{
		storingSrv:  storingSrv,
		analysisSrv: analysisSrv,
		gatewayH:    gwHandler,
	}
}

func TestGatewayEndToEndFlowAndVisualizations(t *testing.T) {
	cluster := startTestCluster(t)

	goodZip := makeZipBytes(t, map[string]string{
		"go.mod":  "module student\n",
		"main.go": "package main\nfunc main() {}\n",
	})
	badZip := makeZipBytes(t, map[string]string{
		"README.md": "# Forgot code",
	})

	// 1. Submit green project.
	body1, ct1 := makeMultipartSubmission(t, "ivanov", "hw-03", "good.zip", goodZip)
	req1 := httptest.NewRequest(http.MethodPost, "/submissions", body1)
	req1.Header.Set("Content-Type", ct1)
	rec1 := httptest.NewRecorder()
	cluster.gatewayH.ServeHTTP(rec1, req1)

	if rec1.Code != http.StatusCreated {
		t.Fatalf("expected 201 for good submission, got %d: %s", rec1.Code, rec1.Body.String())
	}
	var res1 gateway.SubmissionResult
	if err := json.Unmarshal(rec1.Body.Bytes(), &res1); err != nil {
		t.Fatalf("unmarshal res1: %v", err)
	}
	if res1.Report == nil || !res1.Report.Success {
		t.Fatalf("expected green build report, got %+v", res1.Report)
	}

	// 2. Submit red project (include HTML chars in studentId to check XSS escaping in templates).
	body2, ct2 := makeMultipartSubmission(t, "<script>petrov</script>", "hw-03", "readme.zip", badZip)
	req2 := httptest.NewRequest(http.MethodPost, "/submissions", body2)
	req2.Header.Set("Content-Type", ct2)
	rec2 := httptest.NewRecorder()
	cluster.gatewayH.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusCreated {
		t.Fatalf("expected 201 for readme submission, got %d", rec2.Code)
	}
	var res2 gateway.SubmissionResult
	_ = json.Unmarshal(rec2.Body.Bytes(), &res2)
	if res2.Report == nil || res2.Report.Success {
		t.Fatalf("expected red build report, got %+v", res2.Report)
	}

	// 3. Re-analyze submission 1 -> must succeed with 201 and not inflate assignment total.
	reRec := httptest.NewRecorder()
	cluster.gatewayH.ServeHTTP(reRec, httptest.NewRequest(http.MethodPost, "/submissions/"+res1.Submission.ID+"/analysis", nil))
	if reRec.Code != http.StatusCreated {
		t.Fatalf("expected 201 on re-analysis, got %d: %s", reRec.Code, reRec.Body.String())
	}

	// 4. Download file -> exact bytes match.
	dlRec := httptest.NewRecorder()
	cluster.gatewayH.ServeHTTP(dlRec, httptest.NewRequest(http.MethodGet, "/submissions/"+res1.Submission.ID+"/file", nil))
	if dlRec.Code != http.StatusOK || !bytes.Equal(dlRec.Body.Bytes(), goodZip) {
		t.Fatalf("downloaded file mismatch: status=%d len=%d", dlRec.Code, dlRec.Body.Len())
	}

	// 5. Teacher summary JSON.
	sumRec := httptest.NewRecorder()
	cluster.gatewayH.ServeHTTP(sumRec, httptest.NewRequest(http.MethodGet, "/assignments/hw-03/reports", nil))
	if sumRec.Code != http.StatusOK {
		t.Fatalf("expected 200 for summary, got %d", sumRec.Code)
	}
	var summary gateway.AssignmentSummary
	if err := json.Unmarshal(sumRec.Body.Bytes(), &summary); err != nil {
		t.Fatalf("unmarshal summary: %v", err)
	}
	if summary.Total != 2 || summary.Passed != 1 || summary.Failed != 1 {
		t.Fatalf("unexpected summary counts: %+v", summary)
	}

	// 6. HTML dashboard & build card + XSS escaping.
	dashRec := httptest.NewRecorder()
	cluster.gatewayH.ServeHTTP(dashRec, httptest.NewRequest(http.MethodGet, "/assignments/hw-03/dashboard", nil))
	if dashRec.Code != http.StatusOK || !strings.Contains(dashRec.Header().Get("Content-Type"), "text/html") {
		t.Fatalf("unexpected dashboard response: %d %s", dashRec.Code, dashRec.Header().Get("Content-Type"))
	}
	if strings.Contains(dashRec.Body.String(), "<script>petrov</script>") {
		t.Fatalf("HTML dashboard did not escape script tag")
	}
	if !strings.Contains(dashRec.Body.String(), "&lt;script&gt;petrov&lt;/script&gt;") {
		t.Fatalf("expected escaped student name in dashboard")
	}

	cardRec := httptest.NewRecorder()
	cluster.gatewayH.ServeHTTP(cardRec, httptest.NewRequest(http.MethodGet, "/submissions/"+res1.Submission.ID+"/card", nil))
	if cardRec.Code != http.StatusOK || !strings.Contains(cardRec.Body.String(), "Build configuration") {
		t.Fatalf("unexpected build card response: status=%d", cardRec.Code)
	}

	// 7. OpenAPI & Swagger UI & Health.
	specRec := httptest.NewRecorder()
	cluster.gatewayH.ServeHTTP(specRec, httptest.NewRequest(http.MethodGet, "/openapi.yaml", nil))
	if specRec.Code != http.StatusOK || !strings.Contains(specRec.Body.String(), "openapi: 3.0.3") {
		t.Fatalf("expected openapi spec, got %d", specRec.Code)
	}
	swaggerRec := httptest.NewRecorder()
	cluster.gatewayH.ServeHTTP(swaggerRec, httptest.NewRequest(http.MethodGet, "/swagger", nil))
	if swaggerRec.Code != http.StatusOK || !strings.Contains(swaggerRec.Body.String(), "SwaggerUIBundle") {
		t.Fatalf("expected swagger ui html, got %d", swaggerRec.Code)
	}
	healthRec := httptest.NewRecorder()
	cluster.gatewayH.ServeHTTP(healthRec, httptest.NewRequest(http.MethodGet, "/health", nil))
	if healthRec.Code != http.StatusOK || !strings.Contains(healthRec.Body.String(), `"status":"ok"`) {
		t.Fatalf("expected healthy gateway, got %d %s", healthRec.Code, healthRec.Body.String())
	}
}

func TestGatewayHandlesStoringOutage(t *testing.T) {
	cluster := startTestCluster(t)
	cluster.storingSrv.Close()

	body, ct := makeMultipartSubmission(t, "ivanov", "hw-03", "a.zip", []byte("abc"))
	req := httptest.NewRequest(http.MethodPost, "/submissions", body)
	req.Header.Set("Content-Type", ct)
	rec := httptest.NewRecorder()
	cluster.gatewayH.ServeHTTP(rec, req)

	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 when storing is down, got %d: %s", rec.Code, rec.Body.String())
	}
	var errResp httpx.ErrorResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &errResp)
	if errResp.Service != "file-storing" || errResp.SubmissionID != "" {
		t.Fatalf("unexpected storing outage payload: %+v", errResp)
	}
}

func TestGatewayHandlesAnalysisOutageWithRecoveryHint(t *testing.T) {
	cluster := startTestCluster(t)
	cluster.analysisSrv.Close()

	goodZip := makeZipBytes(t, map[string]string{
		"go.mod":  "module ok\n",
		"main.go": "package main\nfunc main() {}\n",
	})
	body, ct := makeMultipartSubmission(t, "ivanov", "hw-03", "good.zip", goodZip)
	req := httptest.NewRequest(http.MethodPost, "/submissions", body)
	req.Header.Set("Content-Type", ct)
	rec := httptest.NewRecorder()
	cluster.gatewayH.ServeHTTP(rec, req)

	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 when analysis is down, got %d: %s", rec.Code, rec.Body.String())
	}
	var errResp httpx.ErrorResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &errResp); err != nil {
		t.Fatalf("unmarshal 503 response: %v", err)
	}
	if errResp.Service != "file-analysis" || errResp.SubmissionID == "" || !strings.Contains(errResp.RetryEndpoint, "/analysis") {
		t.Fatalf("expected submissionId and retryEndpoint in 503 response, got %+v", errResp)
	}

	// Verify the stored file is still downloadable from file-storing even while analysis is down.
	dlRec := httptest.NewRecorder()
	cluster.gatewayH.ServeHTTP(dlRec, httptest.NewRequest(http.MethodGet, "/submissions/"+errResp.SubmissionID+"/file", nil))
	if dlRec.Code != http.StatusOK || !bytes.Equal(dlRec.Body.Bytes(), goodZip) {
		t.Fatalf("expected saved file to remain available, got %d", dlRec.Code)
	}

	// Health endpoint must report degraded status.
	healthRec := httptest.NewRecorder()
	cluster.gatewayH.ServeHTTP(healthRec, httptest.NewRequest(http.MethodGet, "/health", nil))
	if !strings.Contains(healthRec.Body.String(), `"status":"degraded"`) {
		t.Fatalf("expected degraded health status, got %s", healthRec.Body.String())
	}
}

func TestGatewayValidationAndNotFound(t *testing.T) {
	cluster := startTestCluster(t)

	// Missing studentId -> 400.
	body, ct := makeMultipartSubmission(t, "", "hw-03", "a.zip", []byte("abc"))
	req := httptest.NewRequest(http.MethodPost, "/submissions", body)
	req.Header.Set("Content-Type", ct)
	rec := httptest.NewRecorder()
	cluster.gatewayH.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for missing studentId, got %d", rec.Code)
	}

	// Unknown submission -> 404 forwarded from file-storing.
	missRec := httptest.NewRecorder()
	cluster.gatewayH.ServeHTTP(missRec, httptest.NewRequest(http.MethodGet, "/submissions/33333333-3333-3333-3333-333333333333", nil))
	if missRec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for unknown submission, got %d", missRec.Code)
	}
}
