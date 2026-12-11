package gateway

import (
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net/http"

	"vyshbuild/internal/httpx"
)

const multipartOverheadBytes int64 = 1 << 20 // 1 MB overhead for multipart boundaries and form fields

// NewHandler creates the HTTP router for the API Gateway.
func NewHandler(svc *Service, maxFileSize int64, logger *slog.Logger) http.Handler {
	if maxFileSize <= 0 {
		maxFileSize = DefaultMaxFileSize
	}

	mux := http.NewServeMux()
	h := &handler{
		svc:         svc,
		maxFileSize: maxFileSize,
		logger:      logger,
	}

	// System & API documentation
	mux.HandleFunc("GET /{$}", h.homePage)
	mux.HandleFunc("GET /health", h.health)
	mux.HandleFunc("GET /openapi.yaml", h.openAPISpec)
	mux.HandleFunc("GET /swagger", h.swaggerUI)
	mux.HandleFunc("GET /swagger/", h.swaggerUI)

	// Public JSON & binary API
	mux.HandleFunc("POST /submissions", h.submit)
	mux.HandleFunc("GET /submissions/{id}", h.getSubmission)
	mux.HandleFunc("POST /submissions/{id}/analysis", h.reanalyze)
	mux.HandleFunc("GET /submissions/{id}/file", h.downloadFile)
	mux.HandleFunc("GET /assignments/{assignmentId}/reports", h.assignmentReports)

	// HTML visualizations
	mux.HandleFunc("GET /assignments/{assignmentId}/dashboard", h.assignmentDashboard)
	mux.HandleFunc("GET /submissions/{id}/card", h.submissionCard)

	return httpx.Middleware(logger, mux)
}

type handler struct {
	svc         *Service
	maxFileSize int64
	logger      *slog.Logger
}

func (h *handler) homePage(w http.ResponseWriter, r *http.Request) {
	page, err := renderHomePage()
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "internal_error", "Failed to render page")
		return
	}
	writeHTML(w, http.StatusOK, page)
}

func (h *handler) health(w http.ResponseWriter, r *http.Request) {
	httpx.WriteJSON(w, http.StatusOK, h.svc.Health(r.Context()))
}

func (h *handler) openAPISpec(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/yaml; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(OpenAPISpec)
}

func (h *handler) swaggerUI(w http.ResponseWriter, r *http.Request) {
	writeHTML(w, http.StatusOK, []byte(swaggerUIHTML))
}

func (h *handler) submit(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, h.maxFileSize+multipartOverheadBytes)
	if err := r.ParseMultipartForm(8 << 20); err != nil {
		var maxBytesErr *http.MaxBytesError
		if errors.As(err, &maxBytesErr) {
			httpx.WriteError(w, http.StatusRequestEntityTooLarge, "payload_too_large",
				fmt.Sprintf("File exceeds maximum allowed size of %d bytes", h.maxFileSize))
			return
		}
		httpx.WriteError(w, http.StatusBadRequest, "bad_request", "Expected multipart/form-data with studentId, assignmentId, and file")
		return
	}
	if r.MultipartForm != nil {
		defer r.MultipartForm.RemoveAll()
	}

	file, header, err := r.FormFile("file")
	if err != nil {
		httpx.WriteError(w, http.StatusBadRequest, "bad_request", "Form field 'file' is required")
		return
	}
	defer file.Close()

	result, err := h.svc.Submit(
		r.Context(),
		r.FormValue("studentId"),
		r.FormValue("assignmentId"),
		header.Filename,
		file,
	)
	if err != nil {
		h.writeAPIError(w, err)
		return
	}

	w.Header().Set("Location", "/submissions/"+result.Submission.ID)
	httpx.WriteJSON(w, http.StatusCreated, result)
}

func (h *handler) getSubmission(w http.ResponseWriter, r *http.Request) {
	result, err := h.svc.GetSubmission(r.Context(), r.PathValue("id"))
	if err != nil {
		h.writeAPIError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, result)
}

func (h *handler) reanalyze(w http.ResponseWriter, r *http.Request) {
	report, err := h.svc.Reanalyze(r.Context(), r.PathValue("id"))
	if err != nil {
		h.writeAPIError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, report)
}

func (h *handler) downloadFile(w http.ResponseWriter, r *http.Request) {
	download, err := h.svc.DownloadFile(r.Context(), r.PathValue("id"))
	if err != nil {
		h.writeAPIError(w, err)
		return
	}
	defer download.Body.Close()

	disposition := mime.FormatMediaType("attachment", map[string]string{"filename": download.FileName})
	if disposition != "" {
		w.Header().Set("Content-Disposition", disposition)
	}
	w.Header().Set("Content-Type", download.ContentType)
	if download.ContentLength != "" {
		w.Header().Set("Content-Length", download.ContentLength)
	}
	w.WriteHeader(http.StatusOK)

	if _, err := io.Copy(w, download.Body); err != nil {
		h.logger.Error("stream file through gateway failed", "error", err)
	}
}

func (h *handler) assignmentReports(w http.ResponseWriter, r *http.Request) {
	summary, err := h.svc.GetAssignmentSummary(r.Context(), r.PathValue("assignmentId"))
	if err != nil {
		h.writeAPIError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, summary)
}

func (h *handler) assignmentDashboard(w http.ResponseWriter, r *http.Request) {
	summary, err := h.svc.GetAssignmentSummary(r.Context(), r.PathValue("assignmentId"))
	if err != nil {
		h.writeHTMLError(w, err)
		return
	}
	page, err := renderDashboardPage(summary)
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "internal_error", "Failed to render dashboard")
		return
	}
	writeHTML(w, http.StatusOK, page)
}

func (h *handler) submissionCard(w http.ResponseWriter, r *http.Request) {
	result, err := h.svc.GetSubmission(r.Context(), r.PathValue("id"))
	if err != nil {
		h.writeHTMLError(w, err)
		return
	}
	page, err := renderBuildCardPage(result)
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "internal_error", "Failed to render build card")
		return
	}
	writeHTML(w, http.StatusOK, page)
}

func (h *handler) writeAPIError(w http.ResponseWriter, err error) {
	status, resp := mapGatewayError(err)
	if status == http.StatusInternalServerError {
		h.logger.Error("gateway internal error", "error", err)
	}
	httpx.WriteErrorResponse(w, status, resp)
}

func (h *handler) writeHTMLError(w http.ResponseWriter, err error) {
	status, resp := mapGatewayError(err)
	if status == http.StatusInternalServerError {
		h.logger.Error("gateway html error", "error", err)
	}
	page, renderErr := renderErrorPage(status, http.StatusText(status), resp.Message)
	if renderErr != nil {
		httpx.WriteErrorResponse(w, status, resp)
		return
	}
	writeHTML(w, status, page)
}

func mapGatewayError(err error) (int, httpx.ErrorResponse) {
	var valErr *ValidationError
	if errors.As(err, &valErr) {
		return http.StatusBadRequest, httpx.ErrorResponse{
			Error:   "bad_request",
			Message: valErr.Message,
		}
	}

	var unavailErr *ServiceUnavailableError
	if errors.As(err, &unavailErr) {
		return http.StatusServiceUnavailable, httpx.ErrorResponse{
			Error:         "service_unavailable",
			Message:       unavailErr.Message,
			Service:       unavailErr.Service,
			SubmissionID:  unavailErr.SubmissionID,
			RetryEndpoint: unavailErr.RetryEndpoint,
		}
	}

	var dsErr *DownstreamError
	if errors.As(err, &dsErr) {
		return dsErr.StatusCode, httpx.ErrorResponse{
			Error:   dsErr.Code,
			Message: dsErr.Message,
			Service: dsErr.Service,
		}
	}

	return http.StatusInternalServerError, httpx.ErrorResponse{
		Error:   "internal_error",
		Message: "Unexpected gateway error",
	}
}

func writeHTML(w http.ResponseWriter, status int, body []byte) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	_, _ = w.Write(body)
}
