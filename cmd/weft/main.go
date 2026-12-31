package main

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/urfave/cli/v3"
	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/fluidui/window"

	"github.com/omegaatt36/weft/internal/domain"
	"github.com/omegaatt36/weft/internal/repository/localfs"
	"github.com/omegaatt36/weft/internal/repository/remote"
	syncsvc "github.com/omegaatt36/weft/internal/service/sync"
	"github.com/omegaatt36/weft/internal/service/vault"
	"github.com/omegaatt36/weft/internal/ui"
)

const appVersion = "0.1.0"

func main() {
	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo}))
	slog.SetDefault(logger)

	defaultCfgDir, err := os.UserConfigDir()
	if err != nil {
		defaultCfgDir = "."
	}
	defaultCfgPath := filepath.Join(defaultCfgDir, "weft", "config.json")
	defaultVaultDir := filepath.Join(defaultCfgDir, "weft", "vault")

	cmd := &cli.Command{
		Name:    "weft",
		Usage:   "Weft desktop Markdown workspace",
		Version: appVersion,
		Flags: []cli.Flag{
			&cli.StringFlag{
				Name:    "vault",
				Usage:   "Override vault directory path",
				Sources: cli.EnvVars("WEFT_VAULT"),
			},
			&cli.StringFlag{
				Name:    "config",
				Value:   defaultCfgPath,
				Usage:   "Path to desktop config JSON",
				Sources: cli.EnvVars("WEFT_CONFIG"),
			},
		},
		Action: func(ctx context.Context, cmd *cli.Command) error {
			return runDesktop(ctx, cmd, defaultVaultDir, logger)
		},
	}

	if err := cmd.Run(context.Background(), filterLaunchArgs(os.Args)); err != nil {
		logger.Error("weft failed", "err", err)
		os.Exit(1)
	}
}

// filterLaunchArgs drops macOS Finder LaunchServices -psn_* arguments so CLI
// flag parsing does not fail when launched from a .app bundle.
func filterLaunchArgs(args []string) []string {
	if len(args) <= 1 {
		return args
	}
	out := make([]string, 0, len(args))
	out = append(out, args[0])
	for _, arg := range args[1:] {
		if strings.HasPrefix(arg, "-psn_") {
			continue
		}
		out = append(out, arg)
	}
	return out
}

func runDesktop(ctx context.Context, cmd *cli.Command, defaultVaultDir string, logger *slog.Logger) error {
	configPath := cmd.String("config")
	vaultOverride := strings.TrimSpace(cmd.String("vault"))

	cfg, err := ui.LoadConfig(configPath, defaultVaultDir)
	if err != nil {
		logger.Warn("load config failed, using defaults", "path", configPath, "err", err)
		cfg = ui.DefaultConfig(defaultVaultDir)
	}
	if vaultOverride != "" {
		cfg.VaultPath = vaultOverride
	}

	vaultSvc, syncSvc, err := openVaultServices(cfg.VaultPath, cfg.Sync, logger)
	if err != nil {
		return fmt.Errorf("open initial vault %q: %w", cfg.VaultPath, err)
	}
	initCtx, initCancel := context.WithTimeout(ctx, 10*time.Second)
	if _, err := vaultSvc.SeedIfEmpty(initCtx); err != nil {
		logger.Warn("seed empty vault failed", "err", err)
	}
	initCancel()

	var (
		app     *application.App
		mainWin *application.WebviewWindow
		ws      *ui.Workspace
	)
	ws, err = ui.NewWorkspace(ui.Params{
		Vault:      vaultSvc,
		Sync:       syncSvc,
		Config:     cfg,
		ConfigPath: configPath,
		SwitchVault: func(dir string) (ui.VaultService, ui.SyncService, error) {
			return openVaultServices(dir, cfg.Sync, logger)
		},
		ConfigureSync: func(vaultRoot string, syncCfg domain.SyncConfig) (ui.SyncService, error) {
			cfg.Sync = syncCfg
			return buildSyncService(vaultRoot, syncCfg, logger)
		},
		Host: ui.HostActions{
			PickFolder: func() (string, error) {
				if app == nil {
					return "", fmt.Errorf("application not ready")
				}
				var target application.Window
				if mainWin != nil {
					target = mainWin
				} else {
					target = app.Window.Current()
				}
				if target != nil {
					target.Focus()
				}
				dialog := app.Dialog.OpenFile().
					SetTitle("Open Vault Folder").
					SetMessage("Choose a folder to open as a Weft vault").
					SetButtonText("Open Vault").
					CanChooseDirectories(true).
					CanChooseFiles(false).
					CanCreateDirectories(true)
				if ws != nil {
					if dir := ws.CurrentVaultRoot(); dir != "" {
						dialog = dialog.SetDirectory(dir)
					}
				}
				if target != nil {
					dialog = dialog.AttachToWindow(target)
				}
				return dialog.PromptForSingleSelection()
			},
			OpenURL: func(rawURL string) error {
				if app == nil {
					return fmt.Errorf("application not ready")
				}
				return app.Browser.OpenURL(rawURL)
			},
		},
		Logger: logger,
	})
	if err != nil {
		return fmt.Errorf("create workspace: %w", err)
	}

	if err := ws.Initialize(ctx); err != nil {
		return fmt.Errorf("initialize workspace: %w", err)
	}

	app = application.New(application.Options{
		Name: "Weft",
		Mac:  application.MacOptions{ApplicationShouldTerminateAfterLastWindowClosed: true},
		OnShutdown: func() {
			shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			ws.FlushOnShutdown(shutdownCtx)
		},
	})

	registerMenus(app, ws, logger)
	registerShortcuts(app, ws, logger)

	mainWin = app.Window.NewFluidUIWindow(application.FluidUIWindowOptions{
		Title:              "Weft",
		Width:              1320,
		Height:             840,
		MinWidth:           920,
		MinHeight:          600,
		UseApplicationMenu: true,
		Content: window.Content(ws.Element, window.WithView(func(v *window.View) {
			ws.AttachUI(v.UI)
		})),
	})

	if err := app.Run(); err != nil {
		return fmt.Errorf("run application: %w", err)
	}
	return nil
}

func openVaultServices(vaultDir string, syncCfg domain.SyncConfig, logger *slog.Logger) (*vault.Service, ui.SyncService, error) {
	store, err := localfs.NewStore(vaultDir)
	if err != nil {
		return nil, nil, err
	}
	vaultSvc, err := vault.New(store, logger)
	if err != nil {
		return nil, nil, err
	}
	syncSvc, err := buildSyncService(store.Root(), syncCfg, logger)
	if err != nil {
		return nil, nil, err
	}
	return vaultSvc, syncSvc, nil
}

func buildSyncService(vaultRoot string, syncCfg domain.SyncConfig, logger *slog.Logger) (ui.SyncService, error) {
	if strings.TrimSpace(syncCfg.ServerURL) == "" {
		return nil, nil
	}
	localStore, err := localfs.NewStore(vaultRoot)
	if err != nil {
		return nil, err
	}
	remoteClient, err := remote.NewClient(remote.Params{
		BaseURL: syncCfg.ServerURL,
		Token:   syncCfg.Token,
	})
	if err != nil {
		return nil, err
	}
	return syncsvc.New(syncsvc.Params{
		Local:  localStore,
		Remote: remoteClient,
		State:  localfs.NewSyncStateStore(vaultRoot),
		Logger: logger,
	})
}

func registerMenus(app *application.App, ws *ui.Workspace, logger *slog.Logger) {
	menu := app.Menu.New()
	if runtime.GOOS == "darwin" {
		menu.AddRole(application.AppMenu)
	}

	fileMenu := menu.AddSubmenu("File")
	fileMenu.Add("New Note").SetAccelerator("CmdOrCtrl+N").OnClick(func(*application.Context) {
		ws.OpenNewNoteDialog()
	})
	fileMenu.Add("Save Note").SetAccelerator("CmdOrCtrl+S").OnClick(func(*application.Context) {
		go func() {
			if err := ws.SaveCurrent(context.Background()); err != nil {
				logger.Error("menu save failed", "err", err)
			}
		}()
	})
	fileMenu.Add("Open Vault Folder...").SetAccelerator("CmdOrCtrl+O").OnClick(func(*application.Context) {
		ws.OpenVaultPicker()
	})

	viewMenu := menu.AddSubmenu("View")
	viewMenu.Add("Command Palette").SetAccelerator("CmdOrCtrl+K").OnClick(func(*application.Context) {
		ws.OpenCommandPalette()
	})
	viewMenu.Add("Edit Mode").OnClick(func(*application.Context) { ws.SetViewMode(ui.ViewEdit) })
	viewMenu.Add("Split View").SetAccelerator("CmdOrCtrl+E").OnClick(func(*application.Context) { ws.SetViewMode(ui.ViewSplit) })
	viewMenu.Add("Preview Mode").OnClick(func(*application.Context) { ws.SetViewMode(ui.ViewPreview) })
	viewMenu.Add("Toggle Sidebar").SetAccelerator("CmdOrCtrl+\\").OnClick(func(*application.Context) { ws.ToggleLeftPanel() })

	syncMenu := menu.AddSubmenu("Sync")
	syncMenu.Add("Sync Now").OnClick(func(*application.Context) {
		go func() {
			if err := ws.RunSync(context.Background(), nil); err != nil {
				logger.Error("menu sync failed", "err", err)
			}
		}()
	})
	syncMenu.Add("Create Server Backup").OnClick(func(*application.Context) {
		go func() {
			if err := ws.RunBackup(context.Background()); err != nil {
				logger.Error("menu backup failed", "err", err)
			}
		}()
	})
	if runtime.GOOS == "darwin" {
		menu.AddRole(application.WindowMenu)
	}

	app.Menu.Set(menu)
}

func registerShortcuts(app *application.App, ws *ui.Workspace, logger *slog.Logger) {
	app.KeyBinding.Add("CmdOrCtrl+S", func(application.Window) {
		go func() {
			if err := ws.SaveCurrent(context.Background()); err != nil {
				logger.Error("shortcut save failed", "err", err)
			}
		}()
	})
	app.KeyBinding.Add("CmdOrCtrl+K", func(application.Window) {
		ws.OpenCommandPalette()
	})
	app.KeyBinding.Add("CmdOrCtrl+E", func(application.Window) {
		ws.SetViewMode(ui.ViewSplit)
	})
	app.KeyBinding.Add("CmdOrCtrl+\\", func(application.Window) {
		ws.ToggleLeftPanel()
	})
}
