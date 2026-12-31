package domain

import (
	"errors"
	"testing"
)

func TestNormalizeNotePath(t *testing.T) {
	tests := []struct {
		name    string
		raw     string
		want    string
		wantErr error
	}{
		{name: "plain name appends md", raw: "Welcome", want: "Welcome.md"},
		{name: "already has md", raw: "Guides/Syntax.md", want: "Guides/Syntax.md"},
		{name: "uppercase MD kept", raw: "NOTES.MD", want: "NOTES.MD"},
		{name: "windows slashes normalized", raw: `Architecture\Sync`, want: "Architecture/Sync.md"},
		{name: "cjk and spaces allowed", raw: "筆記/每日 待辦", want: "筆記/每日 待辦.md"},
		{name: "trim whitespace", raw: "  index  ", want: "index.md"},
		{name: "empty rejected", raw: "   ", wantErr: ErrInvalidPath},
		{name: "dot rejected", raw: ".", wantErr: ErrInvalidPath},
		{name: "absolute unix rejected", raw: "/etc/passwd", wantErr: ErrInvalidPath},
		{name: "absolute windows rejected", raw: `C:\notes\a.md`, wantErr: ErrInvalidPath},
		{name: "parent traversal rejected", raw: "../secret.md", wantErr: ErrInvalidPath},
		{name: "nested traversal escaping root rejected", raw: "a/../../secret.md", wantErr: ErrInvalidPath},
		{name: "hidden directory rejected", raw: ".weft/state.md", wantErr: ErrInvalidPath},
		{name: "hidden file rejected", raw: "folder/.secret.md", wantErr: ErrInvalidPath},
		{name: "nul character rejected", raw: "a\x00b.md", wantErr: ErrInvalidPath},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := NormalizeNotePath(tc.raw)
			if tc.wantErr != nil {
				if !errors.Is(err, tc.wantErr) {
					t.Fatalf("NormalizeNotePath(%q) err = %v, want %v", tc.raw, err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("NormalizeNotePath(%q) unexpected err = %v", tc.raw, err)
			}
			if got != tc.want {
				t.Fatalf("NormalizeNotePath(%q) = %q, want %q", tc.raw, got, tc.want)
			}
		})
	}
}

func TestNormalizeDirPath(t *testing.T) {
	tests := []struct {
		name    string
		raw     string
		want    string
		wantErr error
	}{
		{name: "empty is root", raw: "", want: ""},
		{name: "dot is root", raw: ".", want: ""},
		{name: "nested dir", raw: `Projects\2026/`, want: "Projects/2026"},
		{name: "hidden dir rejected", raw: ".obsidian", wantErr: ErrInvalidPath},
		{name: "traversal rejected", raw: "../outside", wantErr: ErrInvalidPath},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := NormalizeDirPath(tc.raw)
			if tc.wantErr != nil {
				if !errors.Is(err, tc.wantErr) {
					t.Fatalf("NormalizeDirPath(%q) err = %v, want %v", tc.raw, err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("NormalizeDirPath(%q) unexpected err = %v", tc.raw, err)
			}
			if got != tc.want {
				t.Fatalf("NormalizeDirPath(%q) = %q, want %q", tc.raw, got, tc.want)
			}
		})
	}
}

func TestValidateVaultID(t *testing.T) {
	tests := []struct {
		id      string
		wantErr bool
	}{
		{id: "default", wantErr: false},
		{id: "team_vault-2026", wantErr: false},
		{id: "", wantErr: true},
		{id: "has space", wantErr: true},
		{id: "../evil", wantErr: true},
		{id: "a/b", wantErr: true},
	}

	for _, tc := range tests {
		err := ValidateVaultID(tc.id)
		if tc.wantErr && !errors.Is(err, ErrInvalidVaultID) {
			t.Fatalf("ValidateVaultID(%q) err = %v, want ErrInvalidVaultID", tc.id, err)
		}
		if !tc.wantErr && err != nil {
			t.Fatalf("ValidateVaultID(%q) unexpected err = %v", tc.id, err)
		}
	}
}
