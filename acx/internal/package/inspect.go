package packaging

import (
	"archive/zip"
	"fmt"
	"path"
	"strings"
)

func Inspect(packagePath string) error {
	reader, err := zip.OpenReader(packagePath)
	if err != nil {
		return fmt.Errorf("cannot open ACX container: %w", err)
	}
	defer reader.Close()

	fmt.Printf("ACX Container: %s\n", packagePath)
	fmt.Printf("Files: %d\n\n", len(reader.File))

	hasManifest := false

	for _, file := range reader.File {
		name := path.Clean(file.Name)

		if strings.HasPrefix(name, "../") || path.IsAbs(name) {
			return fmt.Errorf("unsafe path in container: %s", file.Name)
		}

		if name == "acx.toml" {
			hasManifest = true
		}

		fmt.Printf("%-45s %10d bytes\n", file.Name, file.UncompressedSize64)
	}

	if !hasManifest {
		return fmt.Errorf("ACX manifest is missing")
	}

	fmt.Println("\nContainer inspection successful.")
	return nil
}
