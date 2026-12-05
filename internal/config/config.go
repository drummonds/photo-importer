// Package config loads and writes the photo-importer YAML config.
package config

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"gopkg.in/yaml.v3"
)

type Config struct {
	// Source MTP mount root. If empty, the first MTP mount under
	// /run/user/$UID/gvfs/ is used at runtime.
	Source string `yaml:"source"`

	// Sub-path under Source to copy from.
	SubPath string `yaml:"sub_path"`

	// Local destination directory.
	Destination string `yaml:"destination"`

	// Extra args appended to the rsync command.
	RsyncArgs []string `yaml:"rsync_args"`

	// Shell commands run after a successful sync.
	PostSync []string `yaml:"post_sync"`

	// Stores are the local folders of photos that can be archived. When
	// none are listed, the sync destination is the only store.
	Stores []Store `yaml:"stores"`

	// The NAS that holds the photo archive. Empty until configured.
	NAS NAS `yaml:"nas"`
}

// Store is a named local folder of photos.
type Store struct {
	Name string `yaml:"name"`
	Path string `yaml:"path"`

	// Exclude patterns keep files out of the archive: "*-WA[0-9]*" matches
	// file names, "Screenshots/" everything beneath folders of that name.
	Exclude []string `yaml:"exclude"`
}

// PhotoStores returns the configured stores, or the sync destination as the
// store "phone" when none are configured.
func (c Config) PhotoStores() []Store {
	if len(c.Stores) > 0 {
		return c.Stores
	}
	return []Store{{Name: "phone", Path: c.Destination}}
}

// NAS says how to reach the NAS and where its photo folders are.
type NAS struct {
	// SSH is the ssh destination, "user@host". Key login is assumed.
	SSH string `yaml:"ssh"`

	// SSHPort is the ssh port; 0 means ssh's default.
	SSHPort int `yaml:"ssh_port"`

	// PhotoInbox is the folder on the NAS that PhotoPrism imports from.
	PhotoInbox string `yaml:"photo_inbox"`

	// PhotoLibrary is the folder on the NAS holding the originals.
	PhotoLibrary string `yaml:"photo_library"`

	// ImportCommand is run on the NAS, in the PhotoInbox, after photos are
	// staged in its photo-importer folder. It must move them into the
	// PhotoLibrary.
	ImportCommand string `yaml:"import_command"`

	// IndexCommand, when set, is run on the NAS before archiving. Every
	// 40-digit hex word it prints is taken as the SHA-1 of a file already in
	// the PhotoLibrary, and store files with those hashes are not sent.
	IndexCommand string `yaml:"index_command"`
}

func Default() Config {
	home, _ := os.UserHomeDir()
	return Config{
		SubPath:     "Internal storage/DCIM",
		Destination: filepath.Join(home, "Samsung", "Internal storage", "DCIM"),
	}
}

// Path returns the path to the config file (whether or not it exists).
func Path() (string, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "photo-importer", "config.yaml"), nil
}

// Load reads the config file. If it does not exist, returns Default() and
// a nil error — first run is allowed without a config file.
func Load() (Config, error) {
	p, err := Path()
	if err != nil {
		return Config{}, err
	}
	data, err := os.ReadFile(p)
	if errors.Is(err, fs.ErrNotExist) {
		return Default(), nil
	}
	if err != nil {
		return Config{}, fmt.Errorf("read %s: %w", p, err)
	}
	cfg := Default()
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		return Config{}, fmt.Errorf("parse %s: %w", p, err)
	}
	return cfg, nil
}

// WriteDefault writes the default config to disk. Errors if a file already
// exists at the target path.
func WriteDefault() (string, error) {
	p, err := Path()
	if err != nil {
		return "", err
	}
	if _, err := os.Stat(p); err == nil {
		return p, fmt.Errorf("config already exists: %s", p)
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return p, err
	}
	data, err := yaml.Marshal(Default())
	if err != nil {
		return p, err
	}
	if err := os.WriteFile(p, data, 0o644); err != nil {
		return p, err
	}
	return p, nil
}
