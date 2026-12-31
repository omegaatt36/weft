package sync

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/omegaatt36/weft/internal/domain"
)

// LocalVault is the consumer-owned local storage contract required by sync.
type LocalVault interface {
	List(ctx context.Context) ([]domain.Note, error)
	Read(ctx context.Context, path string) (domain.Note, error)
	Write(ctx context.Context, path, content string) (domain.Note, error)
	Delete(ctx context.Context, path string) error
}

// RemoteClient is the consumer-owned HTTP/server contract required by sync.
type RemoteClient interface {
	Health(ctx context.Context) error
	Manifest(ctx context.Context, vaultID string) (domain.VaultManifest, error)
	GetNote(ctx context.Context, vaultID, path string) (domain.Note, error)
	PutNote(ctx context.Context, vaultID, path, content, expectedHash string) (domain.Note, error)
	DeleteNote(ctx context.Context, vaultID, path string) error
	CreateBackup(ctx context.Context, vaultID, label string) (domain.BackupSnapshot, error)
	ListBackups(ctx context.Context, vaultID string) ([]domain.BackupSnapshot, error)
}

// State tracks the last-known synchronized hash of each note in a vault.
type State struct {
	VaultID      string            `json:"vault_id"`
	LastSyncedAt time.Time         `json:"last_synced_at"`
	SyncedHashes map[string]string `json:"synced_hashes"`
}

// StateStore persists synchronization baseline state across client restarts.
type StateStore interface {
	Load(ctx context.Context) (State, error)
	Save(ctx context.Context, state State) error
}

// Params holds dependencies for constructing a sync Service.
type Params struct {
	Local  LocalVault
	Remote RemoteClient
	State  StateStore
	Logger *slog.Logger
	Now    func() time.Time
}

// Service performs 3-way synchronization and remote backup operations.
type Service struct {
	local  LocalVault
	remote RemoteClient
	state  StateStore
	logger *slog.Logger
	now    func() time.Time
}

// New constructs a sync Service and rejects missing required ports.
func New(p Params) (*Service, error) {
	if p.Local == nil || p.Remote == nil || p.State == nil {
		return nil, fmt.Errorf("%w: local vault, remote client, and state store are required", domain.ErrInvalidConfig)
	}
	logger := p.Logger
	if logger == nil {
		logger = slog.Default()
	}
	nowFn := p.Now
	if nowFn == nil {
		nowFn = time.Now
	}
	return &Service{
		local:  p.Local,
		remote: p.Remote,
		state:  p.State,
		logger: logger,
		now:    nowFn,
	}, nil
}

// CheckHealth verifies connectivity to the configured remote server.
func (s *Service) CheckHealth(ctx context.Context) error {
	if err := s.remote.Health(ctx); err != nil {
		return fmt.Errorf("check remote health: %w", err)
	}
	return nil
}

// LastState returns the persisted baseline sync state.
func (s *Service) LastState(ctx context.Context) (State, error) {
	state, err := s.state.Load(ctx)
	if err != nil {
		return State{}, fmt.Errorf("load sync state: %w", err)
	}
	if state.SyncedHashes == nil {
		state.SyncedHashes = make(map[string]string)
	}
	return state, nil
}

// CreateBackup asks the remote server to store a snapshot of vaultID.
func (s *Service) CreateBackup(ctx context.Context, vaultID, label string) (domain.BackupSnapshot, error) {
	if err := domain.ValidateVaultID(vaultID); err != nil {
		return domain.BackupSnapshot{}, err
	}
	snap, err := s.remote.CreateBackup(ctx, vaultID, strings.TrimSpace(label))
	if err != nil {
		return domain.BackupSnapshot{}, fmt.Errorf("create remote backup: %w", err)
	}
	return snap, nil
}

// ListBackups fetches all backup snapshots stored on the server for vaultID.
func (s *Service) ListBackups(ctx context.Context, vaultID string) ([]domain.BackupSnapshot, error) {
	if err := domain.ValidateVaultID(vaultID); err != nil {
		return nil, err
	}
	snaps, err := s.remote.ListBackups(ctx, vaultID)
	if err != nil {
		return nil, fmt.Errorf("list remote backups: %w", err)
	}
	return snaps, nil
}

// Sync reconciles the local vault with the remote server using the stored
// baseline hashes. Divergent edits keep the local note intact and write the
// remote version to a timestamped conflict file.
func (s *Service) Sync(ctx context.Context, vaultID string, progress func(float64)) (domain.SyncReport, error) {
	if err := domain.ValidateVaultID(vaultID); err != nil {
		return domain.SyncReport{}, err
	}
	prev, err := s.LastState(ctx)
	if err != nil {
		return domain.SyncReport{}, err
	}
	baseHashes := make(map[string]string)
	if prev.VaultID == vaultID {
		maps.Copy(baseHashes, prev.SyncedHashes)
	}

	localNotes, err := s.local.List(ctx)
	if err != nil {
		return domain.SyncReport{}, fmt.Errorf("list local vault: %w", err)
	}
	manifest, err := s.remote.Manifest(ctx, vaultID)
	if err != nil {
		return domain.SyncReport{}, fmt.Errorf("fetch remote manifest: %w", err)
	}

	localByPath := make(map[string]domain.Note, len(localNotes))
	allPathsSet := make(map[string]struct{}, len(localNotes)+len(manifest.Entries)+len(baseHashes))
	for _, n := range localNotes {
		n.Hash = cmp.Or(n.Hash, domain.ContentHash(n.Content))
		localByPath[n.Path] = n
		allPathsSet[n.Path] = struct{}{}
	}
	remoteByPath := make(map[string]domain.ManifestEntry, len(manifest.Entries))
	for _, e := range manifest.Entries {
		remoteByPath[e.Path] = e
		allPathsSet[e.Path] = struct{}{}
	}
	for p := range baseHashes {
		allPathsSet[p] = struct{}{}
	}

	paths := slices.Collect(maps.Keys(allPathsSet))
	slices.Sort(paths)

	now := s.now().UTC()
	nextHashes := make(map[string]string, len(paths))
	report := domain.SyncReport{SyncedAt: now}
	total := len(paths)

	for i, notePath := range paths {
		if err := ctx.Err(); err != nil {
			return report, err
		}

		baseHash := baseHashes[notePath]
		localNote, hasLocal := localByPath[notePath]
		localHash := ""
		if hasLocal {
			localHash = localNote.Hash
		}
		remoteEntry, hasRemote := remoteByPath[notePath]
		remoteHash := ""
		if hasRemote {
			remoteHash = remoteEntry.Hash
		}

		switch {
		case localHash == remoteHash:
			if hasLocal {
				nextHashes[notePath] = localHash
			}

		case localHash != baseHash && remoteHash == baseHash:
			if hasLocal {
				saved, err := s.remote.PutNote(ctx, vaultID, notePath, localNote.Content, baseHash)
				if errors.Is(err, domain.ErrConflict) {
					conflictPath, cerr := s.saveRemoteConflict(ctx, vaultID, notePath, now, localByPath)
					if cerr != nil {
						return report, cerr
					}
					report.Conflicts = append(report.Conflicts, conflictPath)
					if baseHash != "" {
						nextHashes[notePath] = baseHash
					}
					break
				}
				if err != nil {
					return report, fmt.Errorf("push note %q: %w", notePath, err)
				}
				nextHashes[notePath] = cmp.Or(saved.Hash, localHash)
				report.Pushed++
			} else {
				if err := s.remote.DeleteNote(ctx, vaultID, notePath); err != nil && !errors.Is(err, domain.ErrNoteNotFound) {
					return report, fmt.Errorf("delete remote note %q: %w", notePath, err)
				}
				report.DeletedRemote++
			}

		case remoteHash != baseHash && localHash == baseHash:
			if hasRemote {
				remoteNote, err := s.remote.GetNote(ctx, vaultID, notePath)
				if err != nil {
					return report, fmt.Errorf("pull note %q: %w", notePath, err)
				}
				written, err := s.local.Write(ctx, notePath, remoteNote.Content)
				if err != nil {
					return report, fmt.Errorf("write pulled note %q: %w", notePath, err)
				}
				nextHashes[notePath] = cmp.Or(written.Hash, remoteHash)
				report.Pulled++
			} else {
				if err := s.local.Delete(ctx, notePath); err != nil && !errors.Is(err, domain.ErrNoteNotFound) {
					return report, fmt.Errorf("delete local note %q: %w", notePath, err)
				}
				report.DeletedLocal++
			}

		default:
			if hasRemote {
				conflictPath, cerr := s.saveRemoteConflict(ctx, vaultID, notePath, now, localByPath)
				if cerr != nil {
					return report, cerr
				}
				report.Conflicts = append(report.Conflicts, conflictPath)
			}
			if baseHash != "" {
				nextHashes[notePath] = baseHash
			}
		}

		if progress != nil && total > 0 {
			progress(float64(i+1) / float64(total))
		}
	}

	if total == 0 && progress != nil {
		progress(1)
	}

	nextState := State{
		VaultID:      vaultID,
		LastSyncedAt: now,
		SyncedHashes: nextHashes,
	}
	if err := s.state.Save(ctx, nextState); err != nil {
		return report, fmt.Errorf("save sync state: %w", err)
	}
	s.logger.InfoContext(ctx, "sync completed",
		"vault", vaultID,
		"pushed", report.Pushed,
		"pulled", report.Pulled,
		"deleted_local", report.DeletedLocal,
		"deleted_remote", report.DeletedRemote,
		"conflicts", len(report.Conflicts),
	)
	return report, nil
}

func (s *Service) saveRemoteConflict(ctx context.Context, vaultID, notePath string, now time.Time, localByPath map[string]domain.Note) (string, error) {
	remoteNote, err := s.remote.GetNote(ctx, vaultID, notePath)
	if err != nil {
		return "", fmt.Errorf("fetch conflicting remote note %q: %w", notePath, err)
	}
	conflictPath := uniqueConflictPath(notePath, now, localByPath)
	written, err := s.local.Write(ctx, conflictPath, remoteNote.Content)
	if err != nil {
		return "", fmt.Errorf("write conflict copy %q: %w", conflictPath, err)
	}
	localByPath[conflictPath] = written
	return conflictPath, nil
}

func uniqueConflictPath(notePath string, now time.Time, existing map[string]domain.Note) string {
	dir := domain.NoteFolder(notePath)
	stem := domain.NoteStem(notePath)
	stamp := now.Format("20060102-150405")
	build := func(suffix string) string {
		name := fmt.Sprintf("%s.conflict-%s%s.md", stem, stamp, suffix)
		if dir == "" {
			return name
		}
		return dir + "/" + name
	}
	candidate := build("")
	for n := 2; ; n++ {
		if _, exists := existing[candidate]; !exists {
			return candidate
		}
		candidate = build(fmt.Sprintf("-%d", n))
	}
}
