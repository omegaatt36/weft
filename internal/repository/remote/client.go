package remote

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/omegaatt36/weft/internal/domain"
	"github.com/omegaatt36/weft/internal/transport/syncapi"
)

// Params configures the HTTP remote sync and backup client.
type Params struct {
	BaseURL    string
	Token      string
	HTTPClient *http.Client
}

// Client calls the Weft /api/v1 HTTP server.
type Client struct {
	baseURL    string
	token      string
	httpClient *http.Client
}

// NewClient validates BaseURL and returns an HTTP sync client.
func NewClient(p Params) (*Client, error) {
	trimmed := strings.TrimRight(strings.TrimSpace(p.BaseURL), "/")
	if trimmed == "" {
		return nil, fmt.Errorf("%w: server URL is empty", domain.ErrInvalidConfig)
	}
	parsed, err := url.Parse(trimmed)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		return nil, fmt.Errorf("%w: server URL must be http or https with a host", domain.ErrInvalidConfig)
	}
	hc := p.HTTPClient
	if hc == nil {
		hc = &http.Client{Timeout: 15 * time.Second}
	}
	return &Client{
		baseURL:    trimmed,
		token:      strings.TrimSpace(p.Token),
		httpClient: hc,
	}, nil
}

// Health verifies the server responds OK on /api/v1/health.
func (c *Client) Health(ctx context.Context) error {
	var resp syncapi.HealthResponse
	return c.doJSON(ctx, http.MethodGet, "/api/v1/health", nil, &resp)
}

// Manifest fetches the remote vault manifest.
func (c *Client) Manifest(ctx context.Context, vaultID string) (domain.VaultManifest, error) {
	endpoint := "/api/v1/vaults/" + url.PathEscape(vaultID) + "/manifest"
	var resp syncapi.ManifestResponse
	if err := c.doJSON(ctx, http.MethodGet, endpoint, nil, &resp); err != nil {
		return domain.VaultManifest{}, err
	}
	entries := make([]domain.ManifestEntry, 0, len(resp.Entries))
	for _, e := range resp.Entries {
		entries = append(entries, domain.ManifestEntry{
			Path:      e.Path,
			Hash:      e.Hash,
			UpdatedAt: e.UpdatedAt,
			Size:      e.Size,
		})
	}
	return domain.VaultManifest{
		VaultID:     resp.VaultID,
		GeneratedAt: resp.GeneratedAt,
		Entries:     entries,
	}, nil
}

// GetNote fetches a note from the remote server.
func (c *Client) GetNote(ctx context.Context, vaultID, notePath string) (domain.Note, error) {
	endpoint := noteEndpoint(vaultID, notePath)
	var resp syncapi.NoteResponse
	if err := c.doJSON(ctx, http.MethodGet, endpoint, nil, &resp); err != nil {
		return domain.Note{}, err
	}
	return domain.Note{
		Path:      resp.Path,
		Title:     domain.ExtractTitle(resp.Path, resp.Content),
		Content:   resp.Content,
		Hash:      resp.Hash,
		Size:      resp.Size,
		UpdatedAt: resp.UpdatedAt,
	}, nil
}

// PutNote uploads a note update guarded by expectedHash when non-empty.
func (c *Client) PutNote(ctx context.Context, vaultID, notePath, content, expectedHash string) (domain.Note, error) {
	endpoint := noteEndpoint(vaultID, notePath)
	req := syncapi.PutNoteRequest{Content: content, ExpectedHash: expectedHash}
	var resp syncapi.NoteResponse
	if err := c.doJSON(ctx, http.MethodPut, endpoint, req, &resp); err != nil {
		return domain.Note{}, err
	}
	return domain.Note{
		Path:      resp.Path,
		Title:     domain.ExtractTitle(resp.Path, resp.Content),
		Content:   resp.Content,
		Hash:      resp.Hash,
		Size:      resp.Size,
		UpdatedAt: resp.UpdatedAt,
	}, nil
}

// DeleteNote deletes a note from the remote server.
func (c *Client) DeleteNote(ctx context.Context, vaultID, notePath string) error {
	return c.doJSON(ctx, http.MethodDelete, noteEndpoint(vaultID, notePath), nil, nil)
}

// CreateBackup triggers a server-side snapshot of vaultID.
func (c *Client) CreateBackup(ctx context.Context, vaultID, label string) (domain.BackupSnapshot, error) {
	endpoint := "/api/v1/vaults/" + url.PathEscape(vaultID) + "/backups"
	var resp syncapi.BackupSnapshotDTO
	if err := c.doJSON(ctx, http.MethodPost, endpoint, syncapi.CreateBackupRequest{Label: label}, &resp); err != nil {
		return domain.BackupSnapshot{}, err
	}
	return domain.BackupSnapshot{
		ID:         resp.ID,
		VaultID:    resp.VaultID,
		NoteCount:  resp.NoteCount,
		TotalBytes: resp.TotalBytes,
		CreatedAt:  resp.CreatedAt,
		Label:      resp.Label,
	}, nil
}

// ListBackups lists all backup snapshots stored on the server for vaultID.
func (c *Client) ListBackups(ctx context.Context, vaultID string) ([]domain.BackupSnapshot, error) {
	endpoint := "/api/v1/vaults/" + url.PathEscape(vaultID) + "/backups"
	var resp syncapi.BackupListResponse
	if err := c.doJSON(ctx, http.MethodGet, endpoint, nil, &resp); err != nil {
		return nil, err
	}
	out := make([]domain.BackupSnapshot, 0, len(resp.Backups))
	for _, b := range resp.Backups {
		out = append(out, domain.BackupSnapshot{
			ID:         b.ID,
			VaultID:    b.VaultID,
			NoteCount:  b.NoteCount,
			TotalBytes: b.TotalBytes,
			CreatedAt:  b.CreatedAt,
			Label:      b.Label,
		})
	}
	return out, nil
}

func noteEndpoint(vaultID, notePath string) string {
	parts := strings.Split(notePath, "/")
	for i, p := range parts {
		parts[i] = url.PathEscape(p)
	}
	return "/api/v1/vaults/" + url.PathEscape(vaultID) + "/notes/" + strings.Join(parts, "/")
}

func (c *Client) doJSON(ctx context.Context, method, endpoint string, body, out any) error {
	var bodyReader io.Reader
	if body != nil {
		payload, err := json.Marshal(body)
		if err != nil {
			return fmt.Errorf("encode request: %w", err)
		}
		bodyReader = bytes.NewReader(payload)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+endpoint, bodyReader)
	if err != nil {
		return fmt.Errorf("build request: %w", err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Accept", "application/json")
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return err
		}
		return fmt.Errorf("%w: %w", domain.ErrRemoteUnavailable, err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode >= 400 {
		return mapHTTPError(resp.StatusCode, resp.Body)
	}
	if out == nil || resp.StatusCode == http.StatusNoContent {
		return nil
	}
	if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
		return fmt.Errorf("decode response: %w", err)
	}
	return nil
}

func mapHTTPError(status int, body io.Reader) error {
	var errResp syncapi.ErrorResponse
	_ = json.NewDecoder(io.LimitReader(body, 64<<10)).Decode(&errResp)
	msg := errResp.Message
	if msg == "" {
		msg = http.StatusText(status)
	}
	switch status {
	case http.StatusUnauthorized, http.StatusForbidden:
		return fmt.Errorf("%w: %s", domain.ErrUnauthorized, msg)
	case http.StatusNotFound:
		return fmt.Errorf("%w: %s", domain.ErrNoteNotFound, msg)
	case http.StatusConflict:
		return fmt.Errorf("%w: %s", domain.ErrConflict, msg)
	case http.StatusBadRequest:
		return fmt.Errorf("%w: %s", domain.ErrInvalidPath, msg)
	default:
		return fmt.Errorf("%w: status %d: %s", domain.ErrRemoteUnavailable, status, msg)
	}
}
