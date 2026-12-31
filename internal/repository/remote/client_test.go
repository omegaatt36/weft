package remote

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/omegaatt36/weft/internal/domain"
	"github.com/omegaatt36/weft/internal/transport/syncapi"
)

func TestClientAuthEncodingAndErrorMapping(t *testing.T) {
	var gotAuth string
	var gotPath string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		gotPath = r.URL.Path
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/health":
			_ = json.NewEncoder(w).Encode(syncapi.HealthResponse{Status: "ok", Version: "v1", Time: time.Now().UTC()})
		case r.Method == http.MethodPut && strings.Contains(r.URL.Path, "notes/"):
			w.WriteHeader(http.StatusOK)
			_ = json.NewEncoder(w).Encode(syncapi.NoteResponse{
				Path:    "Guides/每日 筆記.md",
				Content: "# hi",
				Hash:    domain.ContentHash("# hi"),
				Size:    4,
			})
		case r.Method == http.MethodGet && strings.Contains(r.URL.Path, "missing.md"):
			w.WriteHeader(http.StatusNotFound)
			_ = json.NewEncoder(w).Encode(syncapi.ErrorResponse{Code: "not_found", Message: "missing"})
		case r.Method == http.MethodGet && strings.Contains(r.URL.Path, "conflict.md"):
			w.WriteHeader(http.StatusConflict)
			_ = json.NewEncoder(w).Encode(syncapi.ErrorResponse{Code: "conflict", Message: "hash mismatch"})
		case r.Method == http.MethodGet && strings.Contains(r.URL.Path, "denied.md"):
			w.WriteHeader(http.StatusUnauthorized)
			_ = json.NewEncoder(w).Encode(syncapi.ErrorResponse{Code: "unauthorized", Message: "bad token"})
		default:
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	defer srv.Close()

	client, err := NewClient(Params{BaseURL: srv.URL, Token: "secret"})
	if err != nil {
		t.Fatalf("NewClient: %v", err)
	}
	ctx := context.Background()

	if err := client.Health(ctx); err != nil {
		t.Fatalf("Health: %v", err)
	}
	if gotAuth != "Bearer secret" {
		t.Fatalf("Authorization header = %q, want Bearer secret", gotAuth)
	}

	note, err := client.PutNote(ctx, "main", "Guides/每日 筆記.md", "# hi", "")
	if err != nil {
		t.Fatalf("PutNote: %v", err)
	}
	if note.Path != "Guides/每日 筆記.md" || !strings.HasSuffix(gotPath, "/Guides/每日 筆記.md") {
		t.Fatalf("unexpected note/path: %+v, gotPath=%q", note, gotPath)
	}

	cases := []struct {
		path    string
		wantErr error
	}{
		{"missing.md", domain.ErrNoteNotFound},
		{"conflict.md", domain.ErrConflict},
		{"denied.md", domain.ErrUnauthorized},
	}
	for _, tc := range cases {
		if _, err := client.GetNote(ctx, "main", tc.path); !errors.Is(err, tc.wantErr) {
			t.Fatalf("GetNote(%q) err = %v, want %v", tc.path, err, tc.wantErr)
		}
	}
}
