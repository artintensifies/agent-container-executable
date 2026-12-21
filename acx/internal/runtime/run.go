package runtime

import (
	"archive/zip"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
)

func Run(packagePath string) error {
	absolutePath, err := filepath.Abs(packagePath)
	if err != nil {
		return err
	}

	reader, err := zip.OpenReader(absolutePath)
	if err != nil {
		return fmt.Errorf("cannot open ACX container: %w", err)
	}
	defer reader.Close()

	tempDir, err := os.MkdirTemp("", "acx-instance-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tempDir)

	for _, file := range reader.File {
		target := filepath.Join(tempDir, filepath.FromSlash(file.Name))

		if !filepath.IsLocal(file.Name) {
			return fmt.Errorf("unsafe package path: %s", file.Name)
		}

		if file.FileInfo().IsDir() {
			if err := os.MkdirAll(target, 0755); err != nil {
				return err
			}
			continue
		}

		if err := os.MkdirAll(filepath.Dir(target), 0755); err != nil {
			return err
		}

		source, err := file.Open()
		if err != nil {
			return err
		}

		output, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0644)
		if err != nil {
			source.Close()
			return err
		}

		_, copyErr := output.ReadFrom(source)
		source.Close()
		output.Close()

		if copyErr != nil {
			return copyErr
		}
	}

	sourcePath := filepath.Join(tempDir, "client", "capabilities", "main.go")

	if _, err := os.Stat(sourcePath); err != nil {
		return fmt.Errorf("missing executable entry point: client/capabilities/main.go")
	}

	cmd := exec.Command("go", "run", sourcePath)
	cmd.Dir = tempDir
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	cmd.Stdin = os.Stdin

	fmt.Println("Starting ACX application...")
	return cmd.Run()
}
