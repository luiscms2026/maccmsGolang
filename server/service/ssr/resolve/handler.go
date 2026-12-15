package resolve

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
)

// InternalResolvePath is the frontend internal page resolve endpoint path.
// The integrator mounts NewHTTPHandler on this path; keeping the path constant
// here lets the HTTP contract test exercise the exact URL the SSR client uses.
const InternalResolvePath = "/internal/v1/pages/resolve"

// maxResolveBodyBytes bounds the JSON request body accepted by the internal
// endpoint (the request is a small page description, never content).
const maxResolveBodyBytes = 1 << 20 // 1 MiB

// HTTPHandler exposes Service as the JSON POST endpoint defined by
// ai-development-spec.md §6: POST /internal/v1/pages/resolve.
//
// Request and response bodies use the same wire DTOs as
// ssr/internal/pageapi (Request/Response), so the SSR client can talk to this
// handler without shared Go imports. A provider error is mapped to a
// controlled 502 carrying a generic JSON error, never the provider detail.
type HTTPHandler struct {
	svc *Service
}

// NewHTTPHandler wraps svc as the internal resolve HTTP handler.
func NewHTTPHandler(svc *Service) *HTTPHandler {
	if svc == nil {
		svc = New(nil, nil)
	}
	return &HTTPHandler{svc: svc}
}

// ServeHTTP implements the internal resolve endpoint. The endpoint itself is
// POST-only; the page method being resolved (GET/HEAD) is carried in the JSON
// body's Method field and is the service's first gate.
func (h *HTTPHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if r.URL.Path != "" && r.URL.Path != InternalResolvePath {
		http.NotFound(w, r)
		return
	}
	if r.Body == nil {
		writeJSONError(w, http.StatusBadRequest, "invalid_request")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxResolveBodyBytes)
	dec := json.NewDecoder(r.Body)
	var req Request
	if err := dec.Decode(&req); err != nil {
		if errors.Is(err, io.EOF) {
			writeJSONError(w, http.StatusBadRequest, "invalid_request")
			return
		}
		writeJSONError(w, http.StatusBadRequest, "invalid_request")
		return
	}

	resp, err := h.svc.Resolve(r.Context(), req)
	if err != nil {
		// Provider failures are infrastructure errors: return a controlled 502
		// without leaking the upstream error text.
		writeJSONError(w, http.StatusBadGateway, "resolve_unavailable")
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(resp)
}

func writeJSONError(w http.ResponseWriter, status int, code string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": code})
}
