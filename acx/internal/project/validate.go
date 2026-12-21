package project

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/BurntSushi/toml"
)

type Manifest struct {
	Name          string `toml:"name"`
	FormatVersion int    `toml:"format_version"`
	Description   string `toml:"description"`

	Client struct {
		Enabled bool `toml:"enabled"`
	} `toml:"client"`

	Server struct {
		Enabled bool `toml:"enabled"`
	} `toml:"server"`
}

func Validate(root string) error {
	info, err := os.Stat(root)
	if err != nil {
		return fmt.Errorf("cannot access project: %w", err)
	}
	if !info.IsDir() {
		return fmt.Errorf("project path is not a directory")
	}

	manifestPath := filepath.Join(root, "acx.toml")

	var manifest Manifest
	metadata, err := toml.DecodeFile(manifestPath, &manifest)
	if err != nil {
		return fmt.Errorf("invalid manifest: %w", err)
	}

	if len(metadata.Undecoded()) > 0 {
		return fmt.Errorf("manifest contains unknown fields: %v", metadata.Undecoded())
	}

	if manifest.Name == "" {
		return fmt.Errorf("manifest name is required")
	}
	if manifest.FormatVersion != 1 {
		return fmt.Errorf("unsupported format version: %d", manifest.FormatVersion)
	}
	if !manifest.Client.Enabled || !manifest.Server.Enabled {
		return fmt.Errorf("both client and server must be enabled")
	}

	required := []string{
		"client/capabilities",
		"client/adapters",
		"client/protocols",
		"server/identity",
		"server/authorization",
		"server/credentials",
		"server/policies",
		"assets",
	}

	for _, path := range required {
		fullPath := filepath.Join(root, path)
		info, err := os.Stat(fullPath)

		if err != nil || !info.IsDir() {
			return fmt.Errorf("missing required directory: %s", path)
		}
	}

	return nil
}
