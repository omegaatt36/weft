package ui

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/wailsapp/wails/v3/pkg/fluidui"
	"github.com/wailsapp/wails/v3/pkg/fluidui/lucide"

	"github.com/omegaatt36/weft/internal/domain"
)

const (
	ViewEdit    = "edit"
	ViewSplit   = "split"
	ViewPreview = "preview"
	ViewGraph   = "graph"

	pageEditor = "editor"
	pageGraph  = "graph"
)

// Params supplies dependencies and initial configuration to Workspace.
type Params struct {
	Vault         VaultService
	Sync          SyncService
	Config        AppConfig
	ConfigPath    string
	SwitchVault   VaultSwitcher
	ConfigureSync SyncConfigurator
	Host          HostActions
	Logger        *slog.Logger
}

// Workspace owns the reactive state and FluidUI controllers for Weft.
type Workspace struct {
	mu            sync.RWMutex
	vault         VaultService
	syncSvc       SyncService
	cfg           AppConfig
	configPath    string
	switchVault   VaultSwitcher
	configureSync SyncConfigurator
	host          HostActions
	logger        *slog.Logger

	ui           *fluidui.UI
	treeView     *fluidui.TreeView
	markdownView *fluidui.MarkdownView
	forceGraph   *fluidui.ForceGraph
	toaster      *fluidui.Toaster
	syncDot      *fluidui.StatusDot
	pathBar      *fluidui.PathBar
	syncJob      *fluidui.Job

	leftCollapsed  bool
	rightCollapsed bool
	savedContent   string
	allNotes       []domain.NoteSummary
	allDirs        []string

	// Reactive UI properties (thread-safe across goroutines).
	vaultName        *fluidui.Property[string]
	vaultCount       *fluidui.Property[string]
	activePath       *fluidui.Property[string]
	activeTitle      *fluidui.Property[string]
	editorContent    *fluidui.Property[string]
	isDirty          *fluidui.Property[bool]
	dirtyLabel       *fluidui.Property[string]
	wordStats        *fluidui.Property[string]
	noteMeta         *fluidui.Property[string]
	viewMode         *fluidui.Property[string]
	centerPage       *fluidui.Property[string]
	showEditor       *fluidui.Property[bool]
	showPreview      *fluidui.Property[bool]
	showSplitDivider *fluidui.Property[bool]
	filterQuery      *fluidui.Property[string]
	searchQuery      *fluidui.Property[string]
	syncStatus       *fluidui.Property[string]
	syncConfigured   *fluidui.Property[bool]
	graphSummary     *fluidui.Property[string]

	searchResults *fluidui.Property[[]domain.SearchResult]
	tagCounts     *fluidui.Property[[]domain.TagCount]
	headings      *fluidui.Property[[]domain.Heading]
	backlinks     *fluidui.Property[[]domain.Backlink]
	outgoingLinks *fluidui.Property[[]domain.OutgoingLink]
	backups       *fluidui.Property[[]domain.BackupSnapshot]

	cmdOpen       *fluidui.Property[bool]
	newNoteOpen   *fluidui.Property[bool]
	newFolderOpen *fluidui.Property[bool]
	deleteOpen    *fluidui.Property[bool]
	settingsOpen  *fluidui.Property[bool]

	newNotePath   *fluidui.Property[string]
	newFolderPath *fluidui.Property[string]
	cfgServerURL  *fluidui.Property[string]
	cfgVaultID    *fluidui.Property[string]
	cfgToken      *fluidui.Property[string]
	backupLabel   *fluidui.Property[string]
}

// NewWorkspace constructs a Workspace controller and rejects missing required dependencies.
func NewWorkspace(p Params) (*Workspace, error) {
	if p.Vault == nil {
		return nil, fmt.Errorf("%w: vault service is required", domain.ErrInvalidConfig)
	}
	logger := p.Logger
	if logger == nil {
		logger = slog.Default()
	}
	cfg := p.Config
	if cfg.VaultPath == "" {
		cfg.VaultPath = p.Vault.Root()
	}
	if cfg.Sync.VaultID == "" {
		cfg.Sync.VaultID = "default"
	}
	if !isValidViewMode(cfg.ViewMode) {
		cfg.ViewMode = ViewSplit
	}

	ws := &Workspace{
		vault:            p.Vault,
		syncSvc:          p.Sync,
		cfg:              cfg,
		configPath:       p.ConfigPath,
		switchVault:      p.SwitchVault,
		configureSync:    p.ConfigureSync,
		host:             p.Host,
		logger:           logger,
		syncJob:          fluidui.NewJob(),
		pathBar:          &fluidui.PathBar{},
		vaultName:        fluidui.NewProperty(filepath.Base(p.Vault.Root())),
		vaultCount:       fluidui.NewProperty("0 notes"),
		activePath:       fluidui.NewProperty(""),
		activeTitle:      fluidui.NewProperty("No note open"),
		editorContent:    fluidui.NewProperty(""),
		isDirty:          fluidui.NewProperty(false),
		dirtyLabel:       fluidui.NewProperty("Saved"),
		wordStats:        fluidui.NewProperty("0 words · 0 chars"),
		noteMeta:         fluidui.NewProperty("Select a note to inspect metadata"),
		viewMode:         fluidui.NewProperty(cfg.ViewMode),
		centerPage:       fluidui.NewProperty(pageEditor),
		showEditor:       fluidui.NewProperty(true),
		showPreview:      fluidui.NewProperty(true),
		showSplitDivider: fluidui.NewProperty(true),
		filterQuery:      fluidui.NewProperty(""),
		searchQuery:      fluidui.NewProperty(""),
		syncStatus:       fluidui.NewProperty("Local only"),
		syncConfigured:   fluidui.NewProperty(p.Sync != nil),
		graphSummary:     fluidui.NewProperty("0 notes · 0 links"),
		searchResults:    fluidui.NewProperty([]domain.SearchResult{}),
		tagCounts:        fluidui.NewProperty([]domain.TagCount{}),
		headings:         fluidui.NewProperty([]domain.Heading{}),
		backlinks:        fluidui.NewProperty([]domain.Backlink{}),
		outgoingLinks:    fluidui.NewProperty([]domain.OutgoingLink{}),
		backups:          fluidui.NewProperty([]domain.BackupSnapshot{}),
		cmdOpen:          fluidui.NewProperty(false),
		newNoteOpen:      fluidui.NewProperty(false),
		newFolderOpen:    fluidui.NewProperty(false),
		deleteOpen:       fluidui.NewProperty(false),
		settingsOpen:     fluidui.NewProperty(false),
		newNotePath:      fluidui.NewProperty(""),
		newFolderPath:    fluidui.NewProperty(""),
		cfgServerURL:     fluidui.NewProperty(cfg.Sync.ServerURL),
		cfgVaultID:       fluidui.NewProperty(cfg.Sync.VaultID),
		cfgToken:         fluidui.NewProperty(cfg.Sync.Token),
		backupLabel:      fluidui.NewProperty(""),
	}
	ws.pathBar.OnSelect = func(id string) {
		if id == ws.activePath.Get() {
			return
		}
		ws.filterQuery.Set("")
		ws.postUI(ws.refreshTreeOnUI)
	}
	ws.applyViewMode(cfg.ViewMode)
	if p.Sync != nil {
		ws.syncStatus.Set("Ready to sync")
	}
	return ws, nil
}

// AttachUI binds the live FluidUI instance to the workspace once the window opens.
func (ws *Workspace) AttachUI(ui *fluidui.UI) {
	ws.mu.Lock()
	ws.ui = ui
	ws.mu.Unlock()
	if ui == nil {
		return
	}
	ui.OnActionError = func(failure *fluidui.ActionError) bool {
		ws.logger.Error("ui action failed", "err", failure)
		ws.toast("Action failed", userFacingError(failure.Err), fluidui.Destructive)
		return true
	}
	ws.postUI(func() {
		ws.refreshTreeOnUI()
		ws.refreshPreviewOnUI(ws.editorContent.Get())
		ws.refreshSyncIndicatorOnUI(fluidui.ToneMuted, false, ws.syncStatus.Get())
		if ws.syncSvc != nil {
			ws.refreshSyncIndicatorOnUI(fluidui.ToneInfo, false, ws.syncStatus.Get())
		}
	})
}

// Initialize loads the vault index, tags, graph, and opens an initial note.
func (ws *Workspace) Initialize(ctx context.Context) error {
	if err := ws.reloadIndex(ctx); err != nil {
		return err
	}
	ws.mu.RLock()
	notes := slices.Clone(ws.allNotes)
	syncSvc := ws.syncSvc
	vaultID := ws.cfg.Sync.VaultID
	ws.mu.RUnlock()

	if syncSvc != nil {
		if st, err := syncSvc.LastState(ctx); err == nil && !st.LastSyncedAt.IsZero() {
			msg := "Synced " + st.LastSyncedAt.Local().Format("15:04")
			ws.syncStatus.Set(msg)
			ws.postUI(func() {
				ws.refreshSyncIndicatorOnUI(fluidui.ToneSuccess, false, msg)
			})
		}
		go ws.refreshBackupsQuiet(ctx, syncSvc, vaultID)
	}

	if len(notes) > 0 {
		initial := notes[0].Path
		for _, n := range notes {
			if strings.EqualFold(n.Path, "Welcome.md") {
				initial = n.Path
				break
			}
		}
		if err := ws.OpenNote(ctx, initial); err != nil {
			return err
		}
	}
	return nil
}

// OpenNote saves any dirty draft, loads notePath, and synchronizes all panes.
func (ws *Workspace) OpenNote(ctx context.Context, rawPath string) error {
	if ws.isDirty.Get() && ws.activePath.Get() != "" && ws.activePath.Get() != rawPath {
		if err := ws.SaveCurrent(ctx); err != nil {
			return err
		}
	}
	note, err := ws.currentVault().OpenNote(ctx, rawPath)
	if err != nil {
		return err
	}
	backlinks, err := ws.currentVault().Backlinks(ctx, note.Path)
	if err != nil {
		ws.logger.WarnContext(ctx, "load backlinks failed", "path", note.Path, "err", err)
	}
	outgoing, err := ws.currentVault().OutgoingLinks(ctx, note.Path)
	if err != nil {
		ws.logger.WarnContext(ctx, "load outgoing links failed", "path", note.Path, "err", err)
	}

	ws.mu.Lock()
	ws.savedContent = note.Content
	ws.mu.Unlock()

	ws.activePath.Set(note.Path)
	ws.activeTitle.Set(note.Title)
	ws.isDirty.Set(false)
	ws.dirtyLabel.Set("Saved")
	ws.headings.Set(note.Headings)
	ws.backlinks.Set(backlinks)
	ws.outgoingLinks.Set(outgoing)
	ws.wordStats.Set(formatWordStats(note.Content))
	ws.noteMeta.Set(formatNoteMeta(note))
	ws.updatePathBar(note.Path)

	// Blur before replacing bound text so a focused Textarea never ignores the swap.
	ws.postUI(func() {
		if ws.ui != nil {
			ws.ui.Blur()
		}
		ws.editorContent.Set(note.Content)
		ws.refreshPreviewOnUI(note.Content)
		if ws.treeView != nil {
			_ = ws.treeView.Select(note.Path)
		}
		if ws.forceGraph != nil {
			_ = ws.forceGraph.SetSelected(note.Path)
		}
	})
	return nil
}

// OnEditorChange runs on the UI thread as the user edits Markdown text.
func (ws *Workspace) OnEditorChange(text string) {
	if ws.activePath.Get() == "" {
		return
	}
	ws.mu.RLock()
	saved := ws.savedContent
	ws.mu.RUnlock()

	dirty := text != saved
	ws.isDirty.Set(dirty)
	if dirty {
		ws.dirtyLabel.Set("Unsaved")
	} else {
		ws.dirtyLabel.Set("Saved")
	}
	ws.wordStats.Set(formatWordStats(text))
	ws.headings.Set(domain.ExtractHeadings(text))
	ws.refreshPreviewOnUI(text)
}

// SaveCurrent persists the active note and refreshes vault metadata and graph.
func (ws *Workspace) SaveCurrent(ctx context.Context) error {
	path := ws.activePath.Get()
	if path == "" {
		return nil
	}
	content := ws.editorContent.Get()
	saved, err := ws.currentVault().SaveNote(ctx, path, content)
	if err != nil {
		return err
	}
	ws.mu.Lock()
	ws.savedContent = content
	ws.mu.Unlock()

	ws.isDirty.Set(false)
	ws.dirtyLabel.Set("Saved")
	ws.activeTitle.Set(saved.Title)
	ws.noteMeta.Set(formatNoteMeta(saved))
	ws.headings.Set(saved.Headings)

	if err := ws.reloadIndex(ctx); err != nil {
		ws.logger.WarnContext(ctx, "reload index after save failed", "err", err)
	}
	if backlinks, err := ws.currentVault().Backlinks(ctx, path); err == nil {
		ws.backlinks.Set(backlinks)
	}
	if outgoing, err := ws.currentVault().OutgoingLinks(ctx, path); err == nil {
		ws.outgoingLinks.Set(outgoing)
	}
	ws.toast("Saved", path, fluidui.Default)
	return nil
}

// CreateNote creates and opens a new note from rawPath.
func (ws *Workspace) CreateNote(ctx context.Context, rawPath string) error {
	note, err := ws.currentVault().CreateNote(ctx, rawPath, "")
	if err != nil {
		return err
	}
	ws.newNotePath.Set("")
	ws.newNoteOpen.Set(false)
	if err := ws.reloadIndex(ctx); err != nil {
		return err
	}
	if err := ws.OpenNote(ctx, note.Path); err != nil {
		return err
	}
	ws.SetViewMode(ws.editorModeForCreate())
	ws.toast("Created note", note.Path, fluidui.Default)
	return nil
}

// CreateFolder creates a folder inside the vault and refreshes the file tree.
func (ws *Workspace) CreateFolder(ctx context.Context, rawDir string) error {
	dir, err := ws.currentVault().CreateFolder(ctx, rawDir)
	if err != nil {
		return err
	}
	ws.newFolderPath.Set("")
	ws.newFolderOpen.Set(false)
	if err := ws.reloadIndex(ctx); err != nil {
		return err
	}
	ws.toast("Created folder", dir, fluidui.Default)
	return nil
}

// DeleteCurrent deletes the currently selected note and opens the next available one.
func (ws *Workspace) DeleteCurrent(ctx context.Context) error {
	path := ws.activePath.Get()
	if path == "" {
		return nil
	}
	if err := ws.currentVault().DeleteNote(ctx, path); err != nil {
		return err
	}
	ws.deleteOpen.Set(false)
	ws.activePath.Set("")
	ws.activeTitle.Set("No note open")
	ws.mu.Lock()
	ws.savedContent = ""
	ws.mu.Unlock()
	ws.postUI(func() {
		if ws.ui != nil {
			ws.ui.Blur()
		}
		ws.editorContent.Set("")
		ws.refreshPreviewOnUI("")
	})
	ws.isDirty.Set(false)
	ws.dirtyLabel.Set("Saved")
	ws.headings.Set(nil)
	ws.backlinks.Set(nil)
	ws.outgoingLinks.Set(nil)
	ws.wordStats.Set("0 words · 0 chars")
	ws.noteMeta.Set("Select a note to inspect metadata")
	ws.pathBar.Items = nil
	ws.pathBar.Active = ""

	if err := ws.reloadIndex(ctx); err != nil {
		return err
	}
	ws.mu.RLock()
	remaining := slices.Clone(ws.allNotes)
	ws.mu.RUnlock()
	if len(remaining) > 0 {
		_ = ws.OpenNote(ctx, remaining[0].Path)
	}
	ws.toast("Deleted note", path, fluidui.Default)
	return nil
}

// HandleMarkdownLink resolves [[WikiLinks]] internally and opens external URLs via the host.
func (ws *Workspace) HandleMarkdownLink(href string) {
	if target, ok := domain.ParseWikiLinkHref(href); ok {
		go func() {
			if err := ws.FollowWikiLink(context.Background(), target); err != nil {
				ws.logger.Error("follow wikilink failed", "target", target, "err", err)
				ws.toast("Link error", userFacingError(err), fluidui.Destructive)
			}
		}()
		return
	}
	if strings.HasPrefix(href, "http://") || strings.HasPrefix(href, "https://") || strings.HasPrefix(href, "mailto:") {
		if ws.host.OpenURL != nil {
			if err := ws.host.OpenURL(href); err != nil {
				ws.toast("Open link failed", userFacingError(err), fluidui.Destructive)
			}
		}
	}
}

// FollowWikiLink opens an existing note matching target or creates it if missing.
func (ws *Workspace) FollowWikiLink(ctx context.Context, target string) error {
	resolved, exists, err := ws.currentVault().ResolveWikiLink(ctx, target)
	if err != nil {
		return err
	}
	if exists {
		return ws.OpenNote(ctx, resolved)
	}
	if err := ws.CreateNote(ctx, resolved); err != nil {
		return err
	}
	return nil
}

// RunSearch queries the vault and updates the search results list.
func (ws *Workspace) RunSearch(ctx context.Context, query string) error {
	results, err := ws.currentVault().Search(ctx, query)
	if err != nil {
		return err
	}
	ws.searchResults.Set(results)
	return nil
}

// SetViewMode switches between edit, split, preview, and graph modes.
func (ws *Workspace) SetViewMode(mode string) {
	if !isValidViewMode(mode) {
		return
	}
	ws.applyViewMode(mode)
	ws.mu.Lock()
	ws.cfg.ViewMode = mode
	cfg := ws.cfg
	cfgPath := ws.configPath
	ws.mu.Unlock()
	if cfgPath != "" {
		go func() {
			if err := SaveConfig(cfgPath, cfg); err != nil {
				ws.logger.Warn("persist view mode failed", "err", err)
			}
		}()
	}
	if mode == ViewGraph {
		go func() {
			if err := ws.refreshGraph(context.Background()); err != nil {
				ws.logger.Warn("refresh graph failed", "err", err)
			}
		}()
	}
}

func (ws *Workspace) applyViewMode(mode string) {
	ws.viewMode.Set(mode)
	switch mode {
	case ViewEdit:
		ws.centerPage.Set(pageEditor)
		ws.showEditor.Set(true)
		ws.showPreview.Set(false)
		ws.showSplitDivider.Set(false)
	case ViewPreview:
		ws.centerPage.Set(pageEditor)
		ws.showEditor.Set(false)
		ws.showPreview.Set(true)
		ws.showSplitDivider.Set(false)
	case ViewGraph:
		ws.centerPage.Set(pageGraph)
	default:
		ws.centerPage.Set(pageEditor)
		ws.showEditor.Set(true)
		ws.showPreview.Set(true)
		ws.showSplitDivider.Set(true)
	}
}

// ToggleLeftPanel collapses or restores the left sidebar.
func (ws *Workspace) ToggleLeftPanel() {
	ws.mu.Lock()
	ws.leftCollapsed = !ws.leftCollapsed
	left, right := ws.leftCollapsed, ws.rightCollapsed
	ws.mu.Unlock()
	ws.applyPanelSizes(left, right)
}

// ToggleRightPanel collapses or restores the right inspector pane.
func (ws *Workspace) ToggleRightPanel() {
	ws.mu.Lock()
	ws.rightCollapsed = !ws.rightCollapsed
	left, right := ws.leftCollapsed, ws.rightCollapsed
	ws.mu.Unlock()
	ws.applyPanelSizes(left, right)
}

func (ws *Workspace) applyPanelSizes(leftCollapsed, rightCollapsed bool) {
	ws.postUI(func() {
		if ws.ui == nil {
			return
		}
		leftSize := 22.0
		if leftCollapsed {
			leftSize = 0
		}
		rightSize := 22.0
		if rightCollapsed {
			rightSize = 0
		}
		centerSize := 100 - leftSize - rightSize
		_ = ws.ui.SetResizableLayout(idMainSplit, map[string]float64{
			idLeftPane:   leftSize,
			idCenterPane: centerSize,
			idRightPane:  rightSize,
		})
	})
}

// OpenNewNoteDialog opens the modal dialog for creating a new Markdown note.
func (ws *Workspace) OpenNewNoteDialog() {
	ws.newNoteOpen.Set(true)
}

// OpenCommandPalette populates command items and opens the palette dialog.
func (ws *Workspace) OpenCommandPalette() {
	ws.mu.RLock()
	notes := slices.Clone(ws.allNotes)
	ws.mu.RUnlock()

	items := make([]fluidui.CommandItem, 0, len(notes)+8)
	for _, n := range notes {
		items = append(items, fluidui.CommandItem{
			ID:       "note:" + n.Path,
			Text:     n.Title,
			Value:    n.Title + " " + n.Path,
			Group:    "notes",
			Keywords: append([]string{n.Path}, n.Tags...),
		})
	}
	items = append(items,
		fluidui.CommandItem{ID: "cmd:new-note", Text: "New Note", Group: "commands", Shortcut: "Cmd+N"},
		fluidui.CommandItem{ID: "cmd:new-folder", Text: "New Folder", Group: "commands"},
		fluidui.CommandItem{ID: "cmd:save", Text: "Save Active Note", Group: "commands", Shortcut: "Cmd+S"},
		fluidui.CommandItem{ID: "cmd:mode-edit", Text: "Switch to Edit Mode", Group: "commands"},
		fluidui.CommandItem{ID: "cmd:mode-split", Text: "Switch to Split View", Group: "commands"},
		fluidui.CommandItem{ID: "cmd:mode-preview", Text: "Switch to Preview Mode", Group: "commands"},
		fluidui.CommandItem{ID: "cmd:mode-graph", Text: "Open Link Graph", Group: "commands", Shortcut: "Cmd+G"},
		fluidui.CommandItem{ID: "cmd:sync-settings", Text: "Sync & Backup Settings", Group: "commands"},
	)

	ws.postUI(func() {
		if ws.ui != nil {
			_ = ws.ui.SetCommandQuery(idCommandPalette, "")
			_ = ws.ui.SetCommandItems(idCommandPalette, items)
		}
		ws.cmdOpen.Set(true)
	})
}

func (ws *Workspace) handleCommandSelect(sel fluidui.CommandSelection) {
	ws.cmdOpen.Set(false)
	switch {
	case strings.HasPrefix(sel.ID, "note:"):
		target := strings.TrimPrefix(sel.ID, "note:")
		go func() {
			if err := ws.OpenNote(context.Background(), target); err != nil {
				ws.toast("Open note failed", userFacingError(err), fluidui.Destructive)
			}
		}()
	case sel.ID == "cmd:new-note":
		ws.newNoteOpen.Set(true)
	case sel.ID == "cmd:new-folder":
		ws.newFolderOpen.Set(true)
	case sel.ID == "cmd:save":
		go func() {
			if err := ws.SaveCurrent(context.Background()); err != nil {
				ws.toast("Save failed", userFacingError(err), fluidui.Destructive)
			}
		}()
	case sel.ID == "cmd:mode-edit":
		ws.SetViewMode(ViewEdit)
	case sel.ID == "cmd:mode-split":
		ws.SetViewMode(ViewSplit)
	case sel.ID == "cmd:mode-preview":
		ws.SetViewMode(ViewPreview)
	case sel.ID == "cmd:mode-graph":
		ws.SetViewMode(ViewGraph)
	case sel.ID == "cmd:sync-settings":
		ws.settingsOpen.Set(true)
	}
}

// RunSync executes 3-way sync against the configured server and refreshes the UI.
func (ws *Workspace) RunSync(ctx context.Context, progress func(float64)) error {
	ws.mu.RLock()
	syncSvc := ws.syncSvc
	vaultID := ws.cfg.Sync.VaultID
	ws.mu.RUnlock()
	if syncSvc == nil {
		return errors.New("sync server is not configured")
	}
	if ws.isDirty.Get() {
		if err := ws.SaveCurrent(ctx); err != nil {
			return err
		}
	}
	ws.syncStatus.Set("Syncing...")
	ws.postUI(func() {
		ws.refreshSyncIndicatorOnUI(fluidui.ToneWarning, true, "Syncing with server")
	})

	report, err := syncSvc.Sync(ctx, vaultID, progress)
	if err != nil {
		ws.syncStatus.Set("Sync failed")
		ws.postUI(func() {
			ws.refreshSyncIndicatorOnUI(fluidui.ToneDestructive, false, userFacingError(err))
		})
		return err
	}

	if err := ws.reloadIndex(ctx); err != nil {
		return err
	}
	if active := ws.activePath.Get(); active != "" {
		if _, err := ws.currentVault().OpenNote(ctx, active); err == nil {
			_ = ws.OpenNote(ctx, active)
		}
	}
	msg := fmt.Sprintf("Synced %s (↑%d ↓%d)", report.SyncedAt.Local().Format("15:04"), report.Pushed, report.Pulled)
	tone := fluidui.ToneSuccess
	toastVariant := fluidui.Default
	if len(report.Conflicts) > 0 {
		msg = fmt.Sprintf("Synced with %d conflict(s)", len(report.Conflicts))
		tone = fluidui.ToneWarning
		toastVariant = fluidui.Outline
	}
	ws.syncStatus.Set(msg)
	ws.postUI(func() {
		ws.refreshSyncIndicatorOnUI(tone, false, msg)
	})
	ws.toast("Sync complete", msg, toastVariant)
	return nil
}

// RunBackup creates a server-side backup snapshot and reloads the list.
func (ws *Workspace) RunBackup(ctx context.Context) error {
	ws.mu.RLock()
	syncSvc := ws.syncSvc
	vaultID := ws.cfg.Sync.VaultID
	ws.mu.RUnlock()
	if syncSvc == nil {
		return errors.New("sync server is not configured")
	}
	label := strings.TrimSpace(ws.backupLabel.Get())
	snap, err := syncSvc.CreateBackup(ctx, vaultID, label)
	if err != nil {
		return err
	}
	ws.backupLabel.Set("")
	if snaps, err := syncSvc.ListBackups(ctx, vaultID); err == nil {
		ws.backups.Set(snaps)
	}
	ws.toast("Backup created", fmt.Sprintf("%s (%d notes)", snap.ID, snap.NoteCount), fluidui.Default)
	return nil
}

// TestConnection verifies health against the currently configured server.
func (ws *Workspace) TestConnection(ctx context.Context) error {
	if err := ws.ApplySyncConfig(ctx); err != nil {
		return err
	}
	ws.mu.RLock()
	syncSvc := ws.syncSvc
	ws.mu.RUnlock()
	if syncSvc == nil {
		return errors.New("enter a server URL first")
	}
	if err := syncSvc.CheckHealth(ctx); err != nil {
		ws.postUI(func() {
			ws.refreshSyncIndicatorOnUI(fluidui.ToneDestructive, false, "Server unreachable")
		})
		return err
	}
	ws.syncStatus.Set("Connected")
	ws.postUI(func() {
		ws.refreshSyncIndicatorOnUI(fluidui.ToneSuccess, false, "Connected to sync server")
	})
	ws.toast("Connection OK", "Sync server responded", fluidui.Default)
	return nil
}

// ApplySyncConfig updates remote sync settings and persists config.
func (ws *Workspace) ApplySyncConfig(ctx context.Context) error {
	serverURL := strings.TrimSpace(ws.cfgServerURL.Get())
	vaultID := cmp.Or(strings.TrimSpace(ws.cfgVaultID.Get()), "default")
	token := strings.TrimSpace(ws.cfgToken.Get())

	if serverURL != "" {
		if err := domain.ValidateVaultID(vaultID); err != nil {
			return err
		}
	}

	newSyncCfg := domain.SyncConfig{
		ServerURL: serverURL,
		VaultID:   vaultID,
		Token:     token,
	}

	var nextSync SyncService
	if serverURL != "" && ws.configureSync != nil {
		svc, err := ws.configureSync(ws.currentVault().Root(), newSyncCfg)
		if err != nil {
			return err
		}
		nextSync = svc
	}

	ws.mu.Lock()
	ws.cfg.Sync = newSyncCfg
	ws.syncSvc = nextSync
	cfg := ws.cfg
	cfgPath := ws.configPath
	ws.mu.Unlock()

	ws.syncConfigured.Set(nextSync != nil)
	if nextSync == nil {
		ws.syncStatus.Set("Local only")
		ws.backups.Set(nil)
		ws.postUI(func() {
			ws.refreshSyncIndicatorOnUI(fluidui.ToneMuted, false, "Local only")
		})
	} else {
		ws.syncStatus.Set("Ready to sync")
		ws.postUI(func() {
			ws.refreshSyncIndicatorOnUI(fluidui.ToneInfo, false, "Configured")
		})
		go ws.refreshBackupsQuiet(ctx, nextSync, vaultID)
	}

	if cfgPath != "" {
		if err := SaveConfig(cfgPath, cfg); err != nil {
			return err
		}
	}
	return nil
}

// SwitchVault opens a folder picker and switches the active vault workspace.
func (ws *Workspace) SwitchVault(ctx context.Context) error {
	if ws.host.PickFolder == nil || ws.switchVault == nil {
		return errors.New("vault switching is not available in this session")
	}
	dir, err := ws.host.PickFolder()
	if err != nil || strings.TrimSpace(dir) == "" {
		return err
	}
	if ws.isDirty.Get() {
		if err := ws.SaveCurrent(ctx); err != nil {
			return err
		}
	}
	nextVault, nextSync, err := ws.switchVault(dir)
	if err != nil {
		return err
	}
	ws.mu.Lock()
	ws.vault = nextVault
	ws.syncSvc = nextSync
	ws.cfg.VaultPath = nextVault.Root()
	ws.savedContent = ""
	cfg := ws.cfg
	cfgPath := ws.configPath
	ws.mu.Unlock()

	ws.vaultName.Set(filepath.Base(nextVault.Root()))
	ws.syncConfigured.Set(nextSync != nil)
	if cfgPath != "" {
		if err := SaveConfig(cfgPath, cfg); err != nil {
			ws.logger.WarnContext(ctx, "save config after vault switch failed", "err", err)
		}
	}
	if err := ws.Initialize(ctx); err != nil {
		return err
	}
	ws.toast("Opened vault", nextVault.Root(), fluidui.Default)
	return nil
}

// FlushOnShutdown saves pending edits and cancels background sync jobs.
func (ws *Workspace) FlushOnShutdown(ctx context.Context) {
	ws.syncJob.Cancel()
	if ws.isDirty.Get() && ws.activePath.Get() != "" {
		if err := ws.SaveCurrent(ctx); err != nil {
			ws.logger.ErrorContext(ctx, "failed to save dirty note on shutdown", "err", err)
		}
	}
}

func (ws *Workspace) reloadIndex(ctx context.Context) error {
	notes, err := ws.currentVault().ListNotes(ctx)
	if err != nil {
		return err
	}
	dirs, err := ws.currentVault().ListDirs(ctx)
	if err != nil {
		return err
	}
	tags, err := ws.currentVault().ListTags(ctx)
	if err != nil {
		return err
	}

	ws.mu.Lock()
	ws.allNotes = notes
	ws.allDirs = dirs
	ws.mu.Unlock()

	ws.tagCounts.Set(tags)
	if len(notes) == 1 {
		ws.vaultCount.Set("1 note")
	} else {
		ws.vaultCount.Set(fmt.Sprintf("%d notes", len(notes)))
	}
	ws.postUI(ws.refreshTreeOnUI)
	return ws.refreshGraph(ctx)
}

func (ws *Workspace) refreshGraph(ctx context.Context) error {
	graph, err := ws.currentVault().BuildGraph(ctx)
	if err != nil {
		return err
	}
	ws.graphSummary.Set(fmt.Sprintf("%d notes · %d links", len(graph.Nodes), len(graph.Edges)))

	nodes := make([]fluidui.ForceGraphNode, 0, len(graph.Nodes))
	for _, n := range graph.Nodes {
		radius := 14.0 + min(float64(n.Degree)*2.0, 12.0)
		nodes = append(nodes, fluidui.ForceGraphNode{
			ID:     n.ID,
			Label:  n.Title,
			Group:  cmp.Or(n.Folder, "root"),
			Radius: radius,
		})
	}
	edges := make([]fluidui.ForceGraphEdge, 0, len(graph.Edges))
	for _, e := range graph.Edges {
		edges = append(edges, fluidui.ForceGraphEdge{
			ID:   e.From + "->" + e.To,
			From: e.From,
			To:   e.To,
		})
	}
	active := ws.activePath.Get()
	ws.postUI(func() {
		if ws.forceGraph == nil {
			return
		}
		if err := ws.forceGraph.SetData(nodes, edges); err != nil {
			ws.logger.Warn("update force graph failed", "err", err)
			return
		}
		if active != "" {
			_ = ws.forceGraph.SetSelected(active)
		}
	})
	return nil
}

func (ws *Workspace) refreshTreeOnUI() {
	if ws.treeView == nil {
		return
	}
	ws.mu.RLock()
	notes := slices.Clone(ws.allNotes)
	dirs := slices.Clone(ws.allDirs)
	ws.mu.RUnlock()

	filter := strings.ToLower(strings.TrimSpace(ws.filterQuery.Get()))
	nodes, expanded := buildTreeNodes(notes, dirs, filter)
	active := ws.activePath.Get()
	hasActive := false
	for _, n := range nodes {
		if n.ID == active && !n.Disabled {
			hasActive = true
			break
		}
	}
	if err := ws.treeView.SetTree(nodes, expanded); err != nil {
		ws.logger.Warn("update file tree failed", "err", err)
		return
	}
	if hasActive {
		_ = ws.treeView.Select(active)
	}
}

func buildTreeNodes(notes []domain.NoteSummary, dirs []string, filter string) ([]fluidui.TreeNode, []string) {
	dirSet := make(map[string]struct{})
	addDirChain := func(dir string) {
		for dir != "" {
			dirSet[dir] = struct{}{}
			dir = domain.NoteFolder(dir)
		}
	}
	if filter == "" {
		for _, d := range dirs {
			addDirChain(d)
		}
	}

	var matched []domain.NoteSummary
	for _, n := range notes {
		if filter != "" &&
			!strings.Contains(strings.ToLower(n.Path), filter) &&
			!strings.Contains(strings.ToLower(n.Title), filter) {
			continue
		}
		matched = append(matched, n)
		addDirChain(n.Folder)
	}

	sortedDirs := make([]string, 0, len(dirSet))
	for d := range dirSet {
		sortedDirs = append(sortedDirs, d)
	}
	slices.Sort(sortedDirs)

	nodes := make([]fluidui.TreeNode, 0, len(sortedDirs)+len(matched))
	expanded := make([]string, 0, len(sortedDirs))
	for _, d := range sortedDirs {
		parent := ""
		if p := domain.NoteFolder(d); p != "" {
			parent = "dir:" + p
		}
		id := "dir:" + d
		nodes = append(nodes, fluidui.TreeNode{
			ID:     id,
			Parent: parent,
			Text:   filepath.Base(d),
			Branch: true,
			Icon:   lucide.Folder,
		})
		expanded = append(expanded, id)
	}

	slices.SortFunc(matched, func(a, b domain.NoteSummary) int {
		return strings.Compare(a.Path, b.Path)
	})
	for _, n := range matched {
		parent := ""
		if n.Folder != "" {
			parent = "dir:" + n.Folder
		}
		nodes = append(nodes, fluidui.TreeNode{
			ID:     n.Path,
			Parent: parent,
			Text:   n.Title,
			Icon:   lucide.FileText,
		})
	}
	return nodes, expanded
}

func (ws *Workspace) refreshPreviewOnUI(rawContent string) {
	if ws.markdownView == nil {
		return
	}
	preview := domain.RenderForPreview(rawContent)
	if err := ws.markdownView.SetText(preview); err != nil {
		ws.logger.Warn("update markdown preview failed", "err", err)
	}
}

func (ws *Workspace) refreshSyncIndicatorOnUI(tone fluidui.Tone, pulse bool, label string) {
	if ws.syncDot == nil {
		return
	}
	ws.syncDot.SetTone(tone)
	ws.syncDot.SetPulse(pulse)
	ws.syncDot.SetLabel(label)
}

func (ws *Workspace) updatePathBar(notePath string) {
	parts := strings.Split(notePath, "/")
	steps := make([]fluidui.PathStep, 0, len(parts))
	cur := ""
	for i, part := range parts {
		if i > 0 {
			cur += "/"
		}
		cur += part
		label := part
		if i == len(parts)-1 {
			label = domain.NoteStem(part)
		}
		steps = append(steps, fluidui.PathStep{ID: cur, Text: label})
	}
	ws.pathBar.Items = steps
	ws.pathBar.Active = notePath
}

func (ws *Workspace) refreshBackupsQuiet(ctx context.Context, syncSvc SyncService, vaultID string) {
	snaps, err := syncSvc.ListBackups(ctx, vaultID)
	if err != nil {
		ws.logger.DebugContext(ctx, "list backups skipped", "err", err)
		return
	}
	ws.backups.Set(snaps)
}

func (ws *Workspace) toast(title, desc string, variant fluidui.Variant) {
	ws.postUI(func() {
		if ws.toaster == nil {
			return
		}
		_, _ = ws.toaster.Add(fluidui.ToastOptions{
			Title:       title,
			Description: desc,
			Variant:     variant,
		})
	})
}

func (ws *Workspace) postUI(fn func()) {
	ws.mu.RLock()
	ui := ws.ui
	ws.mu.RUnlock()
	if ui != nil {
		ui.Post(fn)
		return
	}
	fn()
}

func (ws *Workspace) currentVault() VaultService {
	ws.mu.RLock()
	defer ws.mu.RUnlock()
	return ws.vault
}

func (ws *Workspace) editorModeForCreate() string {
	if ws.viewMode.Get() == ViewGraph || ws.viewMode.Get() == ViewPreview {
		return ViewSplit
	}
	return ws.viewMode.Get()
}

func isValidViewMode(mode string) bool {
	switch mode {
	case ViewEdit, ViewSplit, ViewPreview, ViewGraph:
		return true
	}
	return false
}

func formatWordStats(content string) string {
	words, chars, mins := domain.WordStats(content)
	if words == 0 {
		return "0 words · 0 chars"
	}
	return fmt.Sprintf("%d words · %d chars · ~%d min", words, chars, mins)
}

func formatNoteMeta(n domain.Note) string {
	var parts []string
	parts = append(parts, "Path: "+n.Path)
	if len(n.Tags) > 0 {
		parts = append(parts, "Tags: #"+strings.Join(n.Tags, " #"))
	}
	parts = append(parts, fmt.Sprintf("Size: %d B", n.Size))
	if !n.UpdatedAt.IsZero() {
		parts = append(parts, "Updated: "+n.UpdatedAt.Local().Format("2006-01-02 15:04"))
	}
	return strings.Join(parts, "\n")
}

func userFacingError(err error) string {
	if err == nil {
		return ""
	}
	switch {
	case errors.Is(err, domain.ErrInvalidPath):
		return "Invalid note or folder path"
	case errors.Is(err, domain.ErrInvalidVaultID):
		return "Vault ID may only contain letters, numbers, '-' and '_'"
	case errors.Is(err, domain.ErrNoteNotFound):
		return "Note not found"
	case errors.Is(err, domain.ErrNoteAlreadyExists):
		return "A note already exists at that path"
	case errors.Is(err, domain.ErrUnauthorized):
		return "Unauthorized — check your server token"
	case errors.Is(err, domain.ErrConflict):
		return "Sync conflict detected — local note preserved"
	case errors.Is(err, domain.ErrRemoteUnavailable):
		return "Sync server is unreachable"
	default:
		return err.Error()
	}
}
