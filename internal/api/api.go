// Package api is the HTTP layer of the transfers service: it reads requests,
// validates them, calls the store, and writes JSON responses.
package api

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/MrRings/graduate-wireremit/internal/store"
)

// Server holds what the HTTP handlers need.
type Server struct {
	store  *store.Store
	logger *slog.Logger
}

// NewServer returns the service's HTTP handler, with every route registered.
func NewServer(st *store.Store, logger *slog.Logger) http.Handler {
	s := &Server{store: st, logger: logger}

	// Since Go 1.22, the standard library router understands the HTTP method
	// and path parameters like {id}, so no third-party router is needed.
	// A request with the wrong method (for example DELETE /transfers/1)
	// gets 405 Method Not Allowed automatically.
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", s.handleHealth)
	mux.HandleFunc("POST /transfers", s.handleCreateTransfer)
	mux.HandleFunc("GET /transfers/{id}", s.handleGetTransfer)
	mux.HandleFunc("PATCH /transfers/{id}/cancel", s.handleCancelTransfer)
	mux.HandleFunc("GET /customers/{id}/transfers", s.handleListCustomerTransfers)

	// Wrap the router so every request is logged.
	return s.logRequests(mux)
}

// errorResponse is the JSON body of every error, for example:
//
//	{"error": "invalid request", "details": ["amount is required"]}
//
// omitempty leaves "details" out when there are none.
type errorResponse struct {
	Error   string   `json:"error"`
	Details []string `json:"details,omitempty"`
}

// writeJSON sends v as JSON with the given HTTP status code.
func (s *Server) writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	// The status line must be written before the body.
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		// The status is already sent, so all we can do is log it.
		s.logger.Error("writing response", "error", err)
	}
}

// writeError sends an error message as JSON.
func (s *Server) writeError(w http.ResponseWriter, status int, message string, details ...string) {
	s.writeJSON(w, status, errorResponse{Error: message, Details: details})
}

// writeInternalError logs the real error and sends a generic 500 response.
// Database errors can contain table names or other internals, so they are
// never shown to the client.
func (s *Server) writeInternalError(w http.ResponseWriter, r *http.Request, err error) {
	s.logger.Error("request failed", "method", r.Method, "path", r.URL.Path, "error", err)
	s.writeError(w, http.StatusInternalServerError, "internal server error")
}

// pathID reads a path parameter such as {id} and checks it is a positive
// whole number. On failure it writes a 400 response and returns false, so
// handlers can simply return.
func (s *Server) pathID(w http.ResponseWriter, r *http.Request, name, label string) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue(name), 10, 64)
	if err != nil || id <= 0 {
		s.writeError(w, http.StatusBadRequest, label+" must be a positive whole number")
		return 0, false
	}
	return id, true
}

// statusRecorder remembers the status code a handler wrote, so the logging
// middleware can log it. It embeds http.ResponseWriter, so it passes every
// other call straight through.
type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (rec *statusRecorder) WriteHeader(status int) {
	rec.status = status
	rec.ResponseWriter.WriteHeader(status)
}

// logRequests is middleware: a handler that wraps another handler. It logs
// the method, path, status and duration of every request.
func (s *Server) logRequests(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rec, r)
		s.logger.Info("request",
			"method", r.Method,
			"path", r.URL.Path,
			"status", rec.status,
			"duration", time.Since(start).String(),
		)
	})
}
