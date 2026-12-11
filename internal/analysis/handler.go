package analysis

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"

	"vyshbuild/internal/httpx"
)

// NewHandler creates the HTTP router for the File Analysis Service.
func NewHandler(svc *Service, logger *slog.Logger) http.Handler {
	mux := http.NewServeMux()
	h := &handler{svc: svc, logger: logger}

	mux.HandleFunc("GET /health", h.health)
	mux.HandleFunc("POST /reports", h.createReport)
	mux.HandleFunc("GET /reports/{id}", h.getReport)
	mux.HandleFunc("GET /submissions/{submissionId}/reports", h.listBySubmission)
	mux.HandleFunc("GET /assignments/{assignmentId}/reports", h.listByAssignment)

	return httpx.Middleware(logger, mux)
}

type handler struct {
	svc    *Service
	logger *slog.Logger
}

func (h *handler) health(w http.ResponseWriter, r *http.Request) {
	if err := h.svc.Ready(r.Context()); err != nil {
		h.logger.Error("health check failed", "error", err)
		httpx.WriteErrorResponse(w, http.StatusServiceUnavailable, httpx.ErrorResponse{
			Error:   "service_unavailable",
			Message: "File analysis database is unavailable",
			Service: "file-analysis",
		})
		return
	}
	httpx.WriteJSON(w, http.StatusOK, map[string]string{
		"status":  "ok",
		"service": "file-analysis",
	})
}

func (h *handler) createReport(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	var req AnalysisRequest
	dec := json.NewDecoder(r.Body)
	if err := dec.Decode(&req); err != nil {
		httpx.WriteError(w, http.StatusBadRequest, "bad_request", "Invalid JSON payload")
		return
	}

	report, err := h.svc.Analyze(r.Context(), req)
	if err != nil {
		h.writeDomainError(w, err)
		return
	}

	w.Header().Set("Location", "/reports/"+report.ID)
	httpx.WriteJSON(w, http.StatusCreated, report)
}

func (h *handler) getReport(w http.ResponseWriter, r *http.Request) {
	report, err := h.svc.GetReport(r.Context(), r.PathValue("id"))
	if err != nil {
		h.writeDomainError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, report)
}

func (h *handler) listBySubmission(w http.ResponseWriter, r *http.Request) {
	reports, err := h.svc.ListBySubmission(r.Context(), r.PathValue("submissionId"))
	if err != nil {
		h.writeDomainError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, reports)
}

func (h *handler) listByAssignment(w http.ResponseWriter, r *http.Request) {
	reports, err := h.svc.ListLatestByAssignment(r.Context(), r.PathValue("assignmentId"))
	if err != nil {
		h.writeDomainError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, reports)
}

func (h *handler) writeDomainError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, ErrValidation):
		httpx.WriteError(w, http.StatusBadRequest, "bad_request", err.Error())
	case errors.Is(err, ErrNotFound), errors.Is(err, ErrArtifactNotFound):
		httpx.WriteError(w, http.StatusNotFound, "not_found", err.Error())
	case errors.Is(err, ErrStoringUnavailable):
		httpx.WriteErrorResponse(w, http.StatusServiceUnavailable, httpx.ErrorResponse{
			Error:   "service_unavailable",
			Message: "File storing service is unavailable while fetching artifact",
			Service: "file-storing",
		})
	default:
		h.logger.Error("file-analysis internal error", "error", err)
		httpx.WriteError(w, http.StatusInternalServerError, "internal_error", "Internal analysis error")
	}
}
