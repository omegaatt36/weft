// Package syncapi defines the versioned JSON wire contract shared by the
// Weft HTTP server and its remote sync client.
package syncapi

import "time"

// HealthResponse is returned by GET /api/v1/health.
type HealthResponse struct {
	Status  string    `json:"status"`
	Version string    `json:"version"`
	Time    time.Time `json:"time"`
}

// ManifestEntryDTO identifies a single note version inside a vault manifest.
type ManifestEntryDTO struct {
	Path      string    `json:"path"`
	Hash      string    `json:"hash"`
	UpdatedAt time.Time `json:"updated_at"`
	Size      int64     `json:"size"`
}

// ManifestResponse is returned by GET /api/v1/vaults/{vault}/manifest.
type ManifestResponse struct {
	VaultID     string             `json:"vault_id"`
	GeneratedAt time.Time          `json:"generated_at"`
	Entries     []ManifestEntryDTO `json:"entries"`
}

// NoteResponse is returned when reading or writing a note over HTTP.
type NoteResponse struct {
	Path      string    `json:"path"`
	Content   string    `json:"content"`
	Hash      string    `json:"hash"`
	UpdatedAt time.Time `json:"updated_at"`
	Size      int64     `json:"size"`
}

// PutNoteRequest carries a note update and optional optimistic lock hash.
type PutNoteRequest struct {
	Content      string `json:"content"`
	ExpectedHash string `json:"expected_hash,omitempty"`
}

// CreateBackupRequest requests a new server-side snapshot of a vault.
type CreateBackupRequest struct {
	Label string `json:"label,omitempty"`
}

// BackupSnapshotDTO describes a stored backup archive.
type BackupSnapshotDTO struct {
	ID         string    `json:"id"`
	VaultID    string    `json:"vault_id"`
	NoteCount  int       `json:"note_count"`
	TotalBytes int64     `json:"total_bytes"`
	CreatedAt  time.Time `json:"created_at"`
	Label      string    `json:"label,omitempty"`
}

// BackupListResponse is returned by GET /api/v1/vaults/{vault}/backups.
type BackupListResponse struct {
	Backups []BackupSnapshotDTO `json:"backups"`
}

// ErrorResponse is the uniform JSON error shape emitted by the HTTP API.
type ErrorResponse struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}
