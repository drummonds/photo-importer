package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadReadsNAS(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	if err := os.MkdirAll(filepath.Join(dir, "photo-importer"), 0o755); err != nil {
		t.Fatal(err)
	}
	yaml := "nas:\n  ssh: me@nas.example\n  ssh_port: 5522\n  photo_inbox: /volume1/PhotoInbox\n"
	if err := os.WriteFile(filepath.Join(dir, "photo-importer", "config.yaml"), []byte(yaml), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	want := NAS{SSH: "me@nas.example", SSHPort: 5522, PhotoInbox: "/volume1/PhotoInbox"}
	if cfg.NAS != want {
		t.Errorf("NAS = %+v, want %+v", cfg.NAS, want)
	}
	if cfg.SubPath == "" {
		t.Error("defaults lost when the file sets only nas")
	}
}
