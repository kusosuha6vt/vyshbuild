package storing

import (
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"strconv"

	"vyshbuild/internal/httpx"
)

const multipartOverheadBytes int64 = 1 << 20 // 1 MB overhead for multipart boundaries and form fields

// NewHandler creates the HTTP router for the File Storing Service.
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

	mux.HandleFunc("GET /health", h.health)
	mux.HandleFunc("POST /submissions", h.createSubmission)
	mux.HandleFunc("GET /submissions/{id}", h.getSubmission)
	mux.HandleFunc("GET /submissions/{id}/file", h.downloadFile)
	mux.HandleFunc("GET /assignments/{assignmentId}/submissions", h.listByAssignment)

	return httpx.Middleware(logger, mux)
}

type handler struct {
	svc         *Service
	maxFileSize int64
	logger      *slog.Logger
}

func (h *handler) health(w http.ResponseWriter, r *http.Request) {
	if err := h.svc.Ready(r.Context()); err != nil {
		h.logger.Error("health check failed", "error", err)
		httpx.WriteErrorResponse(w, http.StatusServiceUnavailable, httpx.ErrorResponse{
			Error:   "service_unavailable",
			Message: "File storing database is unavailable",
			Service: "file-storing",
		})
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]string{
		"status":  "ok",
		"service": "file-storing",
	})
}

func (h *handler) createSubmission(w http.ResponseWriter, r *http.Request) {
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

	sub, err := h.svc.CreateSubmission(
		r.Context(),
		r.FormValue("studentId"),
		r.FormValue("assignmentId"),
		header.Filename,
		file,
	)
	if err != nil {
		h.writeDomainError(w, err)
		return
	}

	w.Header().Set("Location", "/submissions/"+sub.ID)
	httpx.WriteJSON(w, http.StatusCreated, sub)
}

func (h *handler) getSubmission(w http.ResponseWriter, r *http.Request) {
	sub, err := h.svc.GetSubmission(r.Context(), r.PathValue("id"))
	if err != nil {
		h.writeDomainError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, sub)
}

func (h *handler) downloadFile(w http.ResponseWriter, r *http.Request) {
	sub, rc, err := h.svc.OpenFile(r.Context(), r.PathValue("id"))
	if err != nil {
		h.writeDomainError(w, err)
		return
	}
	defer rc.Close()

	disposition := mime.FormatMediaType("attachment", map[string]string{"filename": sub.FileName})
	if disposition != "" {
		w.Header().Set("Content-Disposition", disposition)
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Length", strconv.FormatInt(sub.FileSize, 10))
	w.Header().Set("X-File-Name", sub.FileName)
	w.WriteHeader(http.StatusOK)

	if _, err := io.Copy(w, rc); err != nil {
		h.logger.Error("stream file failed", "submission_id", sub.ID, "error", err)
	}
}

func (h *handler) listByAssignment(w http.ResponseWriter, r *http.Request) {
	subs, err := h.svc.ListByAssignment(r.Context(), r.PathValue("assignmentId"))
	if err != nil {
		h.writeDomainError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, subs)
}

func (h *handler) writeDomainError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, ErrValidation):
		httpx.WriteError(w, http.StatusBadRequest, "bad_request", err.Error())
	case errors.Is(err, ErrNotFound):
		httpx.WriteError(w, http.StatusNotFound, "not_found", err.Error())
	case errors.Is(err, ErrFileTooLarge):
		httpx.WriteError(w, http.StatusRequestEntityTooLarge, "payload_too_large", err.Error())
	default:
		h.logger.Error("file-storing internal error", "error", err)
		httpx.WriteError(w, http.StatusInternalServerError, "internal_error", "Internal storage error")
	}
}
