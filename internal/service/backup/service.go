package backup

import (
	"context"
	"fmt"
	"log/slog"
	"strings"

	"github.com/omegaatt36/weft/internal/domain"
)

// VaultStore persists versioned Markdown notes per vault ID on the server.
type VaultStore interface {
	Manifest(ctx context.Context, vaultID string) (domain.VaultManifest, error)
	ReadNote(ctx context.Context, vaultID, path string) (domain.Note, error)
	WriteNote(ctx context.Context, vaultID, path, content, expectedHash string) (domain.Note, error)
	DeleteNote(ctx context.Context, vaultID, path string) error
}

// SnapshotStore creates and lists point-in-time vault backup archives.
type SnapshotStore interface {
	CreateSnapshot(ctx context.Context, vaultID, label string) (domain.BackupSnapshot, error)
	ListSnapshots(ctx context.Context, vaultID string) ([]domain.BackupSnapshot, error)
}

// Params holds dependencies for constructing a backup Service.
type Params struct {
	Vaults    VaultStore
	Snapshots SnapshotStore
	Logger    *slog.Logger
}

// Service validates requests and orchestrates server-side note sync and backups.
type Service struct {
	vaults    VaultStore
	snapshots SnapshotStore
	logger    *slog.Logger
}

// New constructs a backup Service and rejects missing required dependencies.
func New(p Params) (*Service, error) {
	if p.Vaults == nil || p.Snapshots == nil {
		return nil, fmt.Errorf("%w: vault store and snapshot store are required", domain.ErrInvalidConfig)
	}
	logger := p.Logger
	if logger == nil {
		logger = slog.Default()
	}
	return &Service{
		vaults:    p.Vaults,
		snapshots: p.Snapshots,
		logger:    logger,
	}, nil
}

// Manifest returns the manifest for vaultID.
func (s *Service) Manifest(ctx context.Context, vaultID string) (domain.VaultManifest, error) {
	if err := domain.ValidateVaultID(vaultID); err != nil {
		return domain.VaultManifest{}, err
	}
	return s.vaults.Manifest(ctx, vaultID)
}

// GetNote returns a single note from vaultID.
func (s *Service) GetNote(ctx context.Context, vaultID, rawPath string) (domain.Note, error) {
	if err := domain.ValidateVaultID(vaultID); err != nil {
		return domain.Note{}, err
	}
	notePath, err := domain.NormalizeNotePath(rawPath)
	if err != nil {
		return domain.Note{}, err
	}
	return s.vaults.ReadNote(ctx, vaultID, notePath)
}

// PutNote writes a note into vaultID, enforcing expectedHash when non-empty.
func (s *Service) PutNote(ctx context.Context, vaultID, rawPath, content, expectedHash string) (domain.Note, error) {
	if err := domain.ValidateVaultID(vaultID); err != nil {
		return domain.Note{}, err
	}
	notePath, err := domain.NormalizeNotePath(rawPath)
	if err != nil {
		return domain.Note{}, err
	}
	return s.vaults.WriteNote(ctx, vaultID, notePath, content, expectedHash)
}

// DeleteNote removes a note from vaultID.
func (s *Service) DeleteNote(ctx context.Context, vaultID, rawPath string) error {
	if err := domain.ValidateVaultID(vaultID); err != nil {
		return err
	}
	notePath, err := domain.NormalizeNotePath(rawPath)
	if err != nil {
		return err
	}
	return s.vaults.DeleteNote(ctx, vaultID, notePath)
}

// CreateBackup snapshots all notes currently in vaultID.
func (s *Service) CreateBackup(ctx context.Context, vaultID, label string) (domain.BackupSnapshot, error) {
	if err := domain.ValidateVaultID(vaultID); err != nil {
		return domain.BackupSnapshot{}, err
	}
	snap, err := s.snapshots.CreateSnapshot(ctx, vaultID, strings.TrimSpace(label))
	if err != nil {
		return domain.BackupSnapshot{}, fmt.Errorf("create snapshot for %q: %w", vaultID, err)
	}
	s.logger.InfoContext(ctx, "created backup snapshot", "vault", vaultID, "snapshot", snap.ID, "notes", snap.NoteCount)
	return snap, nil
}

// ListBackups returns all snapshots stored for vaultID.
func (s *Service) ListBackups(ctx context.Context, vaultID string) ([]domain.BackupSnapshot, error) {
	if err := domain.ValidateVaultID(vaultID); err != nil {
		return nil, err
	}
	return s.snapshots.ListSnapshots(ctx, vaultID)
}
