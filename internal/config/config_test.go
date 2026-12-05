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
	yaml := "nas:\n  ssh: me@nas.example\n  ssh_port: 5522\n  photo_inbox: /volume1/PhotoInbox\n  photo_library: /volume1/PhotoLibrary\n  import_command: importer --go\n  index_command: lister\n"
	if err := os.WriteFile(filepath.Join(dir, "photo-importer", "config.yaml"), []byte(yaml), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	want := NAS{SSH: "me@nas.example", SSHPort: 5522, PhotoInbox: "/volume1/PhotoInbox",
		PhotoLibrary: "/volume1/PhotoLibrary", ImportCommand: "importer --go", IndexCommand: "lister"}
	if cfg.NAS != want {
		t.Errorf("NAS = %+v, want %+v", cfg.NAS, want)
	}
	if cfg.SubPath == "" {
		t.Error("defaults lost when the file sets only nas")
	}
}

func TestStoresDefaultToTheSyncDestination(t *testing.T) {
	cfg := Config{Destination: "/photos/DCIM"}
	got := cfg.PhotoStores()
	if len(got) != 1 || got[0].Name != "phone" || got[0].Path != "/photos/DCIM" {
		t.Errorf("PhotoStores = %+v, want the destination as store phone", got)
	}

	cfg.Stores = []Store{{Name: "camera", Path: "/cards"}}
	got = cfg.PhotoStores()
	if len(got) != 1 || got[0].Name != "camera" {
		t.Errorf("PhotoStores = %+v, want only the configured store", got)
	}
}

func TestStoreExcludePatternsLoad(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	if err := os.MkdirAll(filepath.Join(dir, "photo-importer"), 0o755); err != nil {
		t.Fatal(err)
	}
	yaml := "stores:\n  - name: phone\n    path: /photos\n    exclude: ['*-WA[0-9]*', 'Screenshots/']\n"
	if err := os.WriteFile(filepath.Join(dir, "photo-importer", "config.yaml"), []byte(yaml), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	got := cfg.PhotoStores()
	if len(got) != 1 || len(got[0].Exclude) != 2 || got[0].Exclude[0] != "*-WA[0-9]*" || got[0].Exclude[1] != "Screenshots/" {
		t.Errorf("PhotoStores = %+v", got)
	}
}
