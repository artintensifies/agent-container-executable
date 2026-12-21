package project

import (
	"fmt"
	"os"
	"path/filepath"
)

func Init(name string) error {
	if name == "" {
		return fmt.Errorf("project name cannot be empty")
	}

	root := filepath.Clean(name)

	if _, err := os.Stat(root); err == nil {
		return fmt.Errorf("directory already exists: %s", root)
	} else if !os.IsNotExist(err) {
		return err
	}

	directories := []string{
		"client/capabilities",
		"client/adapters",
		"client/protocols",
		"server/identity",
		"server/authorization",
		"server/credentials",
		"server/policies",
		"assets",
	}

	for _, dir := range directories {
		if err := os.MkdirAll(filepath.Join(root, dir), 0755); err != nil {
			os.RemoveAll(root)
			return err
		}
	}

	manifest := fmt.Sprintf(`name = %q
format_version = 1
description = "ACX application container"

[client]
enabled = true

[server]
enabled = true
`, name)

	if err := os.WriteFile(filepath.Join(root, "acx.toml"), []byte(manifest), 0644); err != nil {
		os.RemoveAll(root)
		return err
	}

	fmt.Printf("Initialized ACX project: %s\n", name)
	return nil
}
