package project

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/BurntSushi/toml"
)

type Manifest struct {
	Name string `toml:"name"`
	FormatVersion int `toml:"format_version"`
	Protocol string `toml:"protocol"`
	Description string `toml:"description"`
	Client struct { Entrypoint string `toml:"entrypoint"` } `toml:"client"`
}

func ReadManifest(root string) (Manifest, error) {
	var m Manifest
	info, err := os.Stat(root)
	if err != nil { return m, fmt.Errorf("cannot access project: %w", err) }
	if !info.IsDir() { return m, fmt.Errorf("project path is not a directory") }
	meta, err := toml.DecodeFile(filepath.Join(root, "acx.toml"), &m)
	if err != nil { return m, fmt.Errorf("invalid manifest: %w", err) }
	if u := meta.Undecoded(); len(u) > 0 { return m, fmt.Errorf("manifest contains unknown fields: %v", u) }
	if strings.TrimSpace(m.Name) == "" { return m, fmt.Errorf("manifest name is required") }
	if m.FormatVersion != 1 { return m, fmt.Errorf("unsupported format version: %d", m.FormatVersion) }
	if m.Protocol != "mcp" { return m, fmt.Errorf("unsupported container protocol %q; only mcp is currently supported", m.Protocol) }
	if m.Client.Entrypoint != "client/capabilities" { return m, fmt.Errorf("client.entrypoint must be client/capabilities") }
	return m, nil
}

func Validate(root string) error {
	if _, err := ReadManifest(root); err != nil { return err }
	for _, rel := range []string{"client/capabilities/main.go", "go.mod"} {
		info, err := os.Lstat(filepath.Join(root, rel))
		if err != nil || !info.Mode().IsRegular() { return fmt.Errorf("missing required file: %s", rel) }
	}
	return nil
}
