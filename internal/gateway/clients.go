package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/url"
	"strings"
	"time"

	"vyshbuild/internal/httpx"
)

// HTTPStoringClient calls the File Storing Service over synchronous HTTP.
type HTTPStoringClient struct {
	baseURL    string
	httpClient *http.Client
}

// NewHTTPStoringClient constructs a StoringClient with an explicit timeout.
func NewHTTPStoringClient(baseURL string, timeout time.Duration) *HTTPStoringClient {
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	return &HTTPStoringClient{
		baseURL:    strings.TrimRight(baseURL, "/"),
		httpClient: &http.Client{Timeout: timeout},
	}
}

func (c *HTTPStoringClient) Upload(
	ctx context.Context,
	studentID string,
	assignmentID string,
	fileName string,
	content io.Reader,
) (Submission, error) {
	pr, pw := io.Pipe()
	mw := multipart.NewWriter(pw)

	go func() {
		var writeErr error
		defer func() {
			_ = mw.Close()
			if writeErr != nil {
				_ = pw.CloseWithError(writeErr)
			} else {
				_ = pw.Close()
			}
		}()

		if err := mw.WriteField("studentId", studentID); err != nil {
			writeErr = err
			return
		}
		if err := mw.WriteField("assignmentId", assignmentID); err != nil {
			writeErr = err
			return
		}
		part, err := mw.CreateFormFile("file", fileName)
		if err != nil {
			writeErr = err
			return
		}
		if _, err := io.Copy(part, content); err != nil {
			writeErr = err
			return
		}
	}()

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/submissions", pr)
	if err != nil {
		_ = pr.Close()
		return Submission{}, &ServiceUnavailableError{
			Service: "file-storing",
			Message: "Failed to create request to file-storing service",
		}
	}
	req.Header.Set("Content-Type", mw.FormDataContentType())

	resp, err := c.httpClient.Do(req)
	if err != nil {
		_ = pr.Close()
		return Submission{}, &ServiceUnavailableError{
			Service: "file-storing",
			Message: "File storing service is unavailable",
		}
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusCreated && resp.StatusCode != http.StatusOK {
		return Submission{}, decodeDownstreamError("file-storing", resp)
	}

	var sub Submission
	if err := json.NewDecoder(resp.Body).Decode(&sub); err != nil {
		return Submission{}, &ServiceUnavailableError{
			Service: "file-storing",
			Message: "File storing service returned an invalid response",
		}
	}
	return sub, nil
}

func (c *HTTPStoringClient) GetSubmission(ctx context.Context, id string) (Submission, error) {
	endpoint := fmt.Sprintf("%s/submissions/%s", c.baseURL, url.PathEscape(id))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return Submission{}, &ServiceUnavailableError{Service: "file-storing", Message: "File storing service is unavailable"}
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return Submission{}, &ServiceUnavailableError{Service: "file-storing", Message: "File storing service is unavailable"}
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return Submission{}, decodeDownstreamError("file-storing", resp)
	}

	var sub Submission
	if err := json.NewDecoder(resp.Body).Decode(&sub); err != nil {
		return Submission{}, &ServiceUnavailableError{Service: "file-storing", Message: "File storing service returned an invalid response"}
	}
	return sub, nil
}

func (c *HTTPStoringClient) DownloadFile(ctx context.Context, id string) (FileDownload, error) {
	endpoint := fmt.Sprintf("%s/submissions/%s/file", c.baseURL, url.PathEscape(id))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return FileDownload{}, &ServiceUnavailableError{Service: "file-storing", Message: "File storing service is unavailable"}
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return FileDownload{}, &ServiceUnavailableError{Service: "file-storing", Message: "File storing service is unavailable"}
	}

	if resp.StatusCode != http.StatusOK {
		defer resp.Body.Close()
		return FileDownload{}, decodeDownstreamError("file-storing", resp)
	}

	fileName := resp.Header.Get("X-File-Name")
	if fileName == "" {
		if _, params, err := mime.ParseMediaType(resp.Header.Get("Content-Disposition")); err == nil {
			fileName = params["filename"]
		}
	}
	if fileName == "" {
		fileName = "submission.bin"
	}

	contentType := resp.Header.Get("Content-Type")
	if contentType == "" {
		contentType = "application/octet-stream"
	}

	return FileDownload{
		FileName:      fileName,
		ContentType:   contentType,
		ContentLength: resp.Header.Get("Content-Length"),
		Body:          resp.Body,
	}, nil
}

func (c *HTTPStoringClient) Health(ctx context.Context) error {
	return checkServiceHealth(ctx, c.httpClient, c.baseURL+"/health", "file-storing")
}

// HTTPAnalysisClient calls the File Analysis Service over synchronous HTTP.
type HTTPAnalysisClient struct {
	baseURL    string
	httpClient *http.Client
}

// NewHTTPAnalysisClient constructs an AnalysisClient with an explicit timeout.
func NewHTTPAnalysisClient(baseURL string, timeout time.Duration) *HTTPAnalysisClient {
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	return &HTTPAnalysisClient{
		baseURL:    strings.TrimRight(baseURL, "/"),
		httpClient: &http.Client{Timeout: timeout},
	}
}

func (c *HTTPAnalysisClient) Analyze(ctx context.Context, payload AnalysisRequest) (BuildReport, error) {
	body, err := json.Marshal(payload)
	if err != nil {
		return BuildReport{}, &ValidationError{Message: "Failed to encode analysis request"}
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/reports", bytes.NewReader(body))
	if err != nil {
		return BuildReport{}, &ServiceUnavailableError{Service: "file-analysis", Message: "File analysis service is unavailable"}
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return BuildReport{}, &ServiceUnavailableError{Service: "file-analysis", Message: "File analysis service is unavailable"}
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusCreated && resp.StatusCode != http.StatusOK {
		return BuildReport{}, decodeDownstreamError("file-analysis", resp)
	}

	var report BuildReport
	if err := json.NewDecoder(resp.Body).Decode(&report); err != nil {
		return BuildReport{}, &ServiceUnavailableError{Service: "file-analysis", Message: "File analysis service returned an invalid response"}
	}
	return report, nil
}

func (c *HTTPAnalysisClient) ListBySubmission(ctx context.Context, submissionID string) ([]BuildReport, error) {
	endpoint := fmt.Sprintf("%s/submissions/%s/reports", c.baseURL, url.PathEscape(submissionID))
	return c.fetchReportList(ctx, endpoint)
}

func (c *HTTPAnalysisClient) ListByAssignment(ctx context.Context, assignmentID string) ([]BuildReport, error) {
	endpoint := fmt.Sprintf("%s/assignments/%s/reports", c.baseURL, url.PathEscape(assignmentID))
	return c.fetchReportList(ctx, endpoint)
}

func (c *HTTPAnalysisClient) fetchReportList(ctx context.Context, endpoint string) ([]BuildReport, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, &ServiceUnavailableError{Service: "file-analysis", Message: "File analysis service is unavailable"}
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, &ServiceUnavailableError{Service: "file-analysis", Message: "File analysis service is unavailable"}
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, decodeDownstreamError("file-analysis", resp)
	}

	var reports []BuildReport
	if err := json.NewDecoder(resp.Body).Decode(&reports); err != nil {
		return nil, &ServiceUnavailableError{Service: "file-analysis", Message: "File analysis service returned an invalid response"}
	}
	if reports == nil {
		return []BuildReport{}, nil
	}
	return reports, nil
}

func (c *HTTPAnalysisClient) Health(ctx context.Context) error {
	return checkServiceHealth(ctx, c.httpClient, c.baseURL+"/health", "file-analysis")
}

func checkServiceHealth(ctx context.Context, client *http.Client, endpoint, service string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return fmt.Errorf("%s unavailable: %w", service, err)
	}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("%s unavailable: %w", service, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%s unhealthy: status %d", service, resp.StatusCode)
	}
	return nil
}

func decodeDownstreamError(service string, resp *http.Response) error {
	var body httpx.ErrorResponse
	_ = json.NewDecoder(io.LimitReader(resp.Body, 16*1024)).Decode(&body)

	msg := strings.TrimSpace(body.Message)
	if msg == "" {
		msg = fmt.Sprintf("%s responded with HTTP %d", service, resp.StatusCode)
	}
	code := strings.TrimSpace(body.Error)
	if code == "" {
		code = "downstream_error"
	}

	if resp.StatusCode >= 500 {
		return &ServiceUnavailableError{
			Service: service,
			Message: msg,
		}
	}

	return &DownstreamError{
		Service:    service,
		StatusCode: resp.StatusCode,
		Code:       code,
		Message:    msg,
	}
}
