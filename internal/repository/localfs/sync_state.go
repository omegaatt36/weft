package localfs

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	syncsvc "github.com/omegaatt36/weft/internal/service/sync"
)

const syncStateRelPath = ".weft/sync-state.json"

// SyncStateStore persists sync baseline hashes inside <vault>/.weft/sync-state.json.
type SyncStateStore struct {
	filePath string
}

// NewSyncStateStore returns a SyncStateStore bound to vaultRoot.
func NewSyncStateStore(vaultRoot string) *SyncStateStore {
	return &SyncStateStore{
		filePath: filepath.Join(vaultRoot, filepath.FromSlash(syncStateRelPath)),
	}
}

// Load reads persisted sync state or returns an empty State when none exists yet.
func (s *SyncStateStore) Load(ctx context.Context) (syncsvc.State, error) {
	if err := ctx.Err(); err != nil {
		return syncsvc.State{}, err
	}
	data, err := os.ReadFile(s.filePath)
	if errors.Is(err, fs.ErrNotExist) {
		return syncsvc.State{SyncedHashes: make(map[string]string)}, nil
	}
	if err != nil {
		return syncsvc.State{}, fmt.Errorf("read sync state: %w", err)
	}
	var state syncsvc.State
	if err := json.Unmarshal(data, &state); err != nil {
		return syncsvc.State{}, fmt.Errorf("decode sync state: %w", err)
	}
	if state.SyncedHashes == nil {
		state.SyncedHashes = make(map[string]string)
	}
	return state, nil
}

// Save atomically persists sync state to disk.
func (s *SyncStateStore) Save(ctx context.Context, state syncsvc.State) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	data, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return fmt.Errorf("encode sync state: %w", err)
	}
	if err := writeFileAtomic(s.filePath, data, 0o600); err != nil {
		return fmt.Errorf("write sync state: %w", err)
	}
	return nil
}
