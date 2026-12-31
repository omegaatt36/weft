package httpapi

import (
	"cmp"
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/omegaatt36/weft/internal/domain"
	"github.com/omegaatt36/weft/internal/transport/syncapi"
)

const maxRequestBodyBytes = 10 << 20 // 10 MiB

// BackupService is the consumer-owned service interface served over HTTP.
type BackupService interface {
	Manifest(ctx context.Context, vaultID string) (domain.VaultManifest, error)
	GetNote(ctx context.Context, vaultID, path string) (domain.Note, error)
	PutNote(ctx context.Context, vaultID, path, content, expectedHash string) (domain.Note, error)
	DeleteNote(ctx context.Context, vaultID, path string) error
	CreateBackup(ctx context.Context, vaultID, label string) (domain.BackupSnapshot, error)
	ListBackups(ctx context.Context, vaultID string) ([]domain.BackupSnapshot, error)
}

// Params configures the HTTP API handler.
type Params struct {
	Service   BackupService
	AuthToken string
	Version   string
	Logger    *slog.Logger
}

type handler struct {
	svc     BackupService
	token   string
	version string
	logger  *slog.Logger
}

// NewHandler constructs the /api/v1 HTTP router wrapped with logging and optional auth.
func NewHandler(p Params) (http.Handler, error) {
	if p.Service == nil {
		return nil, fmt.Errorf("%w: backup service is required", domain.ErrInvalidConfig)
	}
	h := &handler{
		svc:     p.Service,
		token:   strings.TrimSpace(p.AuthToken),
		version: cmp.Or(strings.TrimSpace(p.Version), "0.1.0"),
		logger:  p.Logger,
	}
	if h.logger == nil {
		h.logger = slog.Default()
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/health", h.handleHealth)

	authed := http.NewServeMux()
	authed.HandleFunc("GET /api/v1/vaults/{vault}/manifest", h.handleManifest)
	authed.HandleFunc("GET /api/v1/vaults/{vault}/notes/{path...}", h.handleGetNote)
	authed.HandleFunc("PUT /api/v1/vaults/{vault}/notes/{path...}", h.handlePutNote)
	authed.HandleFunc("DELETE /api/v1/vaults/{vault}/notes/{path...}", h.handleDeleteNote)
	authed.HandleFunc("POST /api/v1/vaults/{vault}/backups", h.handleCreateBackup)
	authed.HandleFunc("GET /api/v1/vaults/{vault}/backups", h.handleListBackups)
	mux.Handle("/api/v1/vaults/", h.requireAuth(authed))

	return h.logRequests(mux), nil
}

func (h *handler) handleHealth(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, syncapi.HealthResponse{
		Status:  "ok",
		Version: h.version,
		Time:    time.Now().UTC(),
	})
}

func (h *handler) handleManifest(w http.ResponseWriter, r *http.Request) {
	manifest, err := h.svc.Manifest(r.Context(), r.PathValue("vault"))
	if err != nil {
		h.writeError(w, r, err)
		return
	}
	entries := make([]syncapi.ManifestEntryDTO, 0, len(manifest.Entries))
	for _, e := range manifest.Entries {
		entries = append(entries, syncapi.ManifestEntryDTO{
			Path:      e.Path,
			Hash:      e.Hash,
			UpdatedAt: e.UpdatedAt,
			Size:      e.Size,
		})
	}
	writeJSON(w, http.StatusOK, syncapi.ManifestResponse{
		VaultID:     manifest.VaultID,
		GeneratedAt: manifest.GeneratedAt,
		Entries:     entries,
	})
}

func (h *handler) handleGetNote(w http.ResponseWriter, r *http.Request) {
	note, err := h.svc.GetNote(r.Context(), r.PathValue("vault"), r.PathValue("path"))
	if err != nil {
		h.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, toNoteResponse(note))
}

func (h *handler) handlePutNote(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxRequestBodyBytes)
	var req syncapi.PutNoteRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			writeJSON(w, http.StatusRequestEntityTooLarge, syncapi.ErrorResponse{
				Code:    "payload_too_large",
				Message: "request body exceeds limit",
			})
			return
		}
		writeJSON(w, http.StatusBadRequest, syncapi.ErrorResponse{
			Code:    "invalid_request",
			Message: "invalid JSON body",
		})
		return
	}
	note, err := h.svc.PutNote(r.Context(), r.PathValue("vault"), r.PathValue("path"), req.Content, req.ExpectedHash)
	if err != nil {
		h.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, toNoteResponse(note))
}

func (h *handler) handleDeleteNote(w http.ResponseWriter, r *http.Request) {
	if err := h.svc.DeleteNote(r.Context(), r.PathValue("vault"), r.PathValue("path")); err != nil {
		h.writeError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *handler) handleCreateBackup(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxRequestBodyBytes)
	var req syncapi.CreateBackupRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil && !errors.Is(err, io.EOF) {
		writeJSON(w, http.StatusBadRequest, syncapi.ErrorResponse{
			Code:    "invalid_request",
			Message: "invalid JSON body",
		})
		return
	}
	snap, err := h.svc.CreateBackup(r.Context(), r.PathValue("vault"), req.Label)
	if err != nil {
		h.writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, toSnapshotDTO(snap))
}

func (h *handler) handleListBackups(w http.ResponseWriter, r *http.Request) {
	snaps, err := h.svc.ListBackups(r.Context(), r.PathValue("vault"))
	if err != nil {
		h.writeError(w, r, err)
		return
	}
	dtos := make([]syncapi.BackupSnapshotDTO, 0, len(snaps))
	for _, s := range snaps {
		dtos = append(dtos, toSnapshotDTO(s))
	}
	writeJSON(w, http.StatusOK, syncapi.BackupListResponse{Backups: dtos})
}

func (h *handler) requireAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if h.token == "" {
			next.ServeHTTP(w, r)
			return
		}
		header := r.Header.Get("Authorization")
		token, ok := strings.CutPrefix(header, "Bearer ")
		if !ok || subtle.ConstantTimeCompare([]byte(token), []byte(h.token)) != 1 {
			writeJSON(w, http.StatusUnauthorized, syncapi.ErrorResponse{
				Code:    "unauthorized",
				Message: "invalid or missing bearer token",
			})
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (h *handler) logRequests(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rw := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rw, r)
		h.logger.InfoContext(r.Context(), "http request",
			"method", r.Method,
			"path", r.URL.Path,
			"status", rw.status,
			"duration_ms", time.Since(start).Milliseconds(),
		)
	})
}

func (h *handler) writeError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, domain.ErrInvalidPath), errors.Is(err, domain.ErrInvalidVaultID):
		writeJSON(w, http.StatusBadRequest, syncapi.ErrorResponse{Code: "invalid_input", Message: err.Error()})
	case errors.Is(err, domain.ErrUnauthorized):
		writeJSON(w, http.StatusUnauthorized, syncapi.ErrorResponse{Code: "unauthorized", Message: "unauthorized"})
	case errors.Is(err, domain.ErrNoteNotFound):
		writeJSON(w, http.StatusNotFound, syncapi.ErrorResponse{Code: "not_found", Message: "note not found"})
	case errors.Is(err, domain.ErrConflict):
		writeJSON(w, http.StatusConflict, syncapi.ErrorResponse{Code: "conflict", Message: "note version conflict"})
	default:
		h.logger.ErrorContext(r.Context(), "internal api error", "err", err, "path", r.URL.Path)
		writeJSON(w, http.StatusInternalServerError, syncapi.ErrorResponse{Code: "internal_error", Message: "internal server error"})
	}
}

func toNoteResponse(n domain.Note) syncapi.NoteResponse {
	return syncapi.NoteResponse{
		Path:      n.Path,
		Content:   n.Content,
		Hash:      n.Hash,
		UpdatedAt: n.UpdatedAt,
		Size:      n.Size,
	}
}

func toSnapshotDTO(s domain.BackupSnapshot) syncapi.BackupSnapshotDTO {
	return syncapi.BackupSnapshotDTO{
		ID:         s.ID,
		VaultID:    s.VaultID,
		NoteCount:  s.NoteCount,
		TotalBytes: s.TotalBytes,
		CreatedAt:  s.CreatedAt,
		Label:      s.Label,
	}
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (r *statusRecorder) WriteHeader(code int) {
	r.status = code
	r.ResponseWriter.WriteHeader(code)
}
