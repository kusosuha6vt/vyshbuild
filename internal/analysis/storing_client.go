package analysis

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// HTTPStoringClient downloads artifact bytes from the File Storing Service over HTTP.
type HTTPStoringClient struct {
	baseURL     string
	httpClient  *http.Client
	maxFileSize int64
}

// NewHTTPStoringClient constructs a client with an explicit timeout and read cap.
func NewHTTPStoringClient(baseURL string, timeout time.Duration, maxFileSize int64) *HTTPStoringClient {
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	if maxFileSize <= 0 {
		maxFileSize = DefaultMaxFileSize
	}
	return &HTTPStoringClient{
		baseURL:     strings.TrimRight(baseURL, "/"),
		httpClient:  &http.Client{Timeout: timeout},
		maxFileSize: maxFileSize,
	}
}

// Download fetches the raw artifact bytes for submissionID.
func (c *HTTPStoringClient) Download(ctx context.Context, submissionID string) ([]byte, error) {
	endpoint := fmt.Sprintf("%s/submissions/%s/file", c.baseURL, url.PathEscape(submissionID))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, fmt.Errorf("%w: build request: %v", ErrStoringUnavailable, err)
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrStoringUnavailable, err)
	}
	defer resp.Body.Close()

	switch {
	case resp.StatusCode == http.StatusOK:
		data, err := io.ReadAll(io.LimitReader(resp.Body, c.maxFileSize+1))
		if err != nil {
			return nil, fmt.Errorf("%w: read artifact body: %v", ErrStoringUnavailable, err)
		}
		return data, nil
	case resp.StatusCode == http.StatusNotFound:
		return nil, fmt.Errorf("%w: submission %s", ErrArtifactNotFound, submissionID)
	case resp.StatusCode >= 500:
		return nil, fmt.Errorf("%w: upstream status %d", ErrStoringUnavailable, resp.StatusCode)
	default:
		return nil, fmt.Errorf("%w: unexpected storing response %d", ErrStoringUnavailable, resp.StatusCode)
	}
}
