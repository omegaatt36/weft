package httpapi_test

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/omegaatt36/weft/internal/handler/httpapi"
	"github.com/omegaatt36/weft/internal/repository/localfs"
	"github.com/omegaatt36/weft/internal/repository/remote"
	"github.com/omegaatt36/weft/internal/repository/serverfs"
	"github.com/omegaatt36/weft/internal/service/backup"
	syncsvc "github.com/omegaatt36/weft/internal/service/sync"
)

func TestHTTPAuthEnforcement(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	store, err := serverfs.NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc, err := backup.New(backup.Params{Vaults: store, Snapshots: store, Logger: logger})
	if err != nil {
		t.Fatal(err)
	}
	h, err := httpapi.NewHandler(httpapi.Params{Service: svc, AuthToken: "top-secret", Logger: logger})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	defer srv.Close()

	get := func(url string) *http.Response {
		t.Helper()
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, url, nil)
		if err != nil {
			t.Fatal(err)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		return resp
	}

	resp := get(srv.URL + "/api/v1/health")
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("health status = %d, want 200", resp.StatusCode)
	}

	resp = get(srv.URL + "/api/v1/vaults/main/manifest")
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauthed manifest status = %d, want 401", resp.StatusCode)
	}
}

func TestEndToEndClientServerSyncAndBackup(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	ctx := context.Background()

	serverStore, err := serverfs.NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	backupSvc, err := backup.New(backup.Params{Vaults: serverStore, Snapshots: serverStore, Logger: logger})
	if err != nil {
		t.Fatal(err)
	}
	handler, err := httpapi.NewHandler(httpapi.Params{
		Service:   backupSvc,
		AuthToken: "sync-token",
		Version:   "test",
		Logger:    logger,
	})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(handler)
	defer srv.Close()

	makeClient := func(dir string) (*localfs.Store, *syncsvc.Service) {
		t.Helper()
		localStore, err := localfs.NewStore(dir)
		if err != nil {
			t.Fatal(err)
		}
		remoteClient, err := remote.NewClient(remote.Params{BaseURL: srv.URL, Token: "sync-token"})
		if err != nil {
			t.Fatal(err)
		}
		svc, err := syncsvc.New(syncsvc.Params{
			Local:  localStore,
			Remote: remoteClient,
			State:  localfs.NewSyncStateStore(dir),
			Logger: logger,
		})
		if err != nil {
			t.Fatal(err)
		}
		return localStore, svc
	}

	vaultA, syncA := makeClient(t.TempDir())
	vaultB, syncB := makeClient(t.TempDir())

	// Client A creates notes (including folder + spaces + CJK) and pushes them.
	if _, err := vaultA.Write(ctx, "Architecture/Client-Server Sync.md", "# Sync\nInitial draft\n"); err != nil {
		t.Fatal(err)
	}
	if _, err := vaultA.Write(ctx, "筆記/日常 紀錄.md", "# 紀錄\n第一天\n"); err != nil {
		t.Fatal(err)
	}
	repA1, err := syncA.Sync(ctx, "team-vault", nil)
	if err != nil {
		t.Fatalf("syncA push: %v", err)
	}
	if repA1.Pushed != 2 {
		t.Fatalf("repA1.Pushed = %d, want 2", repA1.Pushed)
	}

	// Client B pulls both notes from the server.
	repB1, err := syncB.Sync(ctx, "team-vault", nil)
	if err != nil {
		t.Fatalf("syncB pull: %v", err)
	}
	if repB1.Pulled != 2 {
		t.Fatalf("repB1.Pulled = %d, want 2", repB1.Pulled)
	}

	// Both edit the same note offline, then sync.
	if _, err := vaultA.Write(ctx, "Architecture/Client-Server Sync.md", "# Sync\nEdited by A\n"); err != nil {
		t.Fatal(err)
	}
	if _, err := vaultB.Write(ctx, "Architecture/Client-Server Sync.md", "# Sync\nEdited by B\n"); err != nil {
		t.Fatal(err)
	}
	if _, err := syncA.Sync(ctx, "team-vault", nil); err != nil {
		t.Fatalf("syncA push edit: %v", err)
	}
	repB2, err := syncB.Sync(ctx, "team-vault", nil)
	if err != nil {
		t.Fatalf("syncB conflict sync: %v", err)
	}
	if len(repB2.Conflicts) != 1 {
		t.Fatalf("expected 1 conflict copy on B, got %+v", repB2)
	}
	localB, err := vaultB.Read(ctx, "Architecture/Client-Server Sync.md")
	if err != nil || localB.Content != "# Sync\nEdited by B\n" {
		t.Fatalf("Client B local edit lost: %+v err=%v", localB, err)
	}
	conflictCopy, err := vaultB.Read(ctx, repB2.Conflicts[0])
	if err != nil || conflictCopy.Content != "# Sync\nEdited by A\n" {
		t.Fatalf("conflict copy missing A content: %+v err=%v", conflictCopy, err)
	}

	// Create and list a server-side backup snapshot.
	snap, err := syncA.CreateBackup(ctx, "team-vault", "milestone-1")
	if err != nil {
		t.Fatalf("CreateBackup: %v", err)
	}
	if snap.NoteCount != 2 || snap.Label != "milestone-1" {
		t.Fatalf("unexpected snapshot: %+v", snap)
	}
	backups, err := syncB.ListBackups(ctx, "team-vault")
	if err != nil || len(backups) != 1 || backups[0].ID != snap.ID {
		t.Fatalf("ListBackups = (%+v, %v)", backups, err)
	}
}
