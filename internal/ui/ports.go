package ui

import (
	"context"

	"github.com/omegaatt36/weft/internal/domain"
	syncsvc "github.com/omegaatt36/weft/internal/service/sync"
)

// VaultService is the consumer-owned local vault contract used by the desktop UI.
type VaultService interface {
	Root() string
	ListNotes(ctx context.Context) ([]domain.NoteSummary, error)
	ListDirs(ctx context.Context) ([]string, error)
	OpenNote(ctx context.Context, path string) (domain.Note, error)
	CreateNote(ctx context.Context, path, initialContent string) (domain.Note, error)
	SaveNote(ctx context.Context, path, content string) (domain.Note, error)
	DeleteNote(ctx context.Context, path string) error
	CreateFolder(ctx context.Context, dirPath string) (string, error)
	ResolveWikiLink(ctx context.Context, target string) (resolvedPath string, exists bool, err error)
	Search(ctx context.Context, query string) ([]domain.SearchResult, error)
	ListTags(ctx context.Context) ([]domain.TagCount, error)
	Backlinks(ctx context.Context, targetPath string) ([]domain.Backlink, error)
	OutgoingLinks(ctx context.Context, sourcePath string) ([]domain.OutgoingLink, error)
	BuildGraph(ctx context.Context) (domain.VaultGraph, error)
}

// SyncService is the consumer-owned client/server sync and backup contract.
type SyncService interface {
	CheckHealth(ctx context.Context) error
	Sync(ctx context.Context, vaultID string, progress func(float64)) (domain.SyncReport, error)
	CreateBackup(ctx context.Context, vaultID, label string) (domain.BackupSnapshot, error)
	ListBackups(ctx context.Context, vaultID string) ([]domain.BackupSnapshot, error)
	LastState(ctx context.Context) (syncsvc.State, error)
}

// VaultSwitcher opens another vault directory and returns its bound services.
type VaultSwitcher func(dir string) (VaultService, SyncService, error)

// SyncConfigurator rebuilds the remote sync service after settings change.
type SyncConfigurator func(vaultRoot string, cfg domain.SyncConfig) (SyncService, error)

// HostActions exposes native desktop capabilities injected by the Wails shell.
type HostActions struct {
	PickFolder func() (string, error)
	OpenURL    func(url string) error
}
