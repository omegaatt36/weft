package ui

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/omegaatt36/weft/internal/domain"
)

// AppConfig stores desktop preferences persisted between launches.
type AppConfig struct {
	VaultPath string            `json:"vault_path"`
	Sync      domain.SyncConfig `json:"sync"`
	ViewMode  string            `json:"view_mode"`
}

// DefaultConfig returns sensible initial settings for a first launch.
func DefaultConfig(defaultVault string) AppConfig {
	return AppConfig{
		VaultPath: defaultVault,
		Sync: domain.SyncConfig{
			VaultID: "default",
		},
		ViewMode: ViewSplit,
	}
}

// LoadConfig reads JSON config from path, returning defaults when the file is absent.
func LoadConfig(path, defaultVault string) (AppConfig, error) {
	cfg := DefaultConfig(defaultVault)
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return cfg, nil
	}
	if err != nil {
		return cfg, fmt.Errorf("read config %q: %w", path, err)
	}
	if err := json.Unmarshal(data, &cfg); err != nil {
		return cfg, fmt.Errorf("decode config %q: %w", path, err)
	}
	if cfg.VaultPath == "" {
		cfg.VaultPath = defaultVault
	}
	if cfg.Sync.VaultID == "" {
		cfg.Sync.VaultID = "default"
	}
	if !isValidViewMode(cfg.ViewMode) {
		cfg.ViewMode = ViewSplit
	}
	return cfg, nil
}

// SaveConfig writes cfg atomically with restricted permissions because it may contain a token.
func SaveConfig(path string, cfg AppConfig) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create config dir %q: %w", dir, err)
	}
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return fmt.Errorf("encode config: %w", err)
	}
	tmp, err := os.CreateTemp(dir, ".weft-cfg-*")
	if err != nil {
		return fmt.Errorf("create temp config: %w", err)
	}
	tmpPath := tmp.Name()
	keep := false
	defer func() {
		if !keep {
			_ = os.Remove(tmpPath)
		}
	}()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, path); err != nil {
		return err
	}
	keep = true
	return nil
}
