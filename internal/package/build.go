package packaging

import (
	"archive/zip"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

func Build(projectPath, outputPath, targetOS, targetArch string) error {
	if targetOS == "" || targetArch == "" { return fmt.Errorf("target OS and architecture are required") }
	projectAbs, err := filepath.Abs(projectPath)
	if err != nil { return err }
	if outputPath == "" {
		outputPath = filepath.Join(projectAbs, filepath.Base(projectAbs)+".acx")
	}
	outputAbs, err := filepath.Abs(outputPath)
	if err != nil { return err }
	buildDir, err := os.MkdirTemp("", "acx-build-*")
	if err != nil { return err }
	defer os.RemoveAll(buildDir)

	tidy := exec.Command("go", "mod", "tidy")
	tidy.Dir = projectAbs
	tidy.Env = withEnv(os.Environ(), map[string]string{"GOTOOLCHAIN":"auto"})
	tidy.Stdout, tidy.Stderr = os.Stdout, os.Stderr
	if err := tidy.Run(); err != nil { return fmt.Errorf("resolve container dependencies: %w", err) }

	bin := "acx-app"
	if targetOS == "windows" { bin += ".exe" }
	binPath := filepath.Join(buildDir, bin)
	cmd := exec.Command("go", "build", "-trimpath", "-buildvcs=false", "-o", binPath, "./client/capabilities")
	cmd.Dir = projectAbs
	cmd.Env = withEnv(os.Environ(), map[string]string{"GOOS":targetOS, "GOARCH":targetArch, "CGO_ENABLED":"0"})
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil { return fmt.Errorf("compile MCP container for %s/%s: %w", targetOS, targetArch, err) }

	if err := os.MkdirAll(filepath.Dir(outputAbs), 0755); err != nil { return err }
	tmp := outputAbs + ".tmp"
	_ = os.Remove(tmp)
	out, err := os.Create(tmp)
	if err != nil { return err }
	zw := zip.NewWriter(out)
	added := map[string]bool{}
	add := func(name, srcPath string) error {
		if added[name] { return fmt.Errorf("duplicate package path: %s", name) }
		added[name] = true
		info, err := os.Stat(srcPath)
		if err != nil { return err }
		h, err := zip.FileInfoHeader(info)
		if err != nil { return err }
		h.Name, h.Method = name, zip.Deflate
		h.Modified = time.Date(1980, 1, 1, 0, 0, 0, 0, time.UTC)
		dst, err := zw.CreateHeader(h)
		if err != nil { return err }
		src, err := os.Open(srcPath)
		if err != nil { return err }
		_, copyErr := io.Copy(dst, src)
		closeErr := src.Close()
		if copyErr != nil { return copyErr }
		return closeErr
	}
	walkErr := filepath.Walk(projectAbs, func(p string, info os.FileInfo, walkErr error) error {
		if walkErr != nil { return walkErr }
		if info.Mode()&os.ModeSymlink != 0 { return fmt.Errorf("symbolic links are not allowed: %s", p) }
		rel, err := filepath.Rel(projectAbs, p)
		if err != nil { return err }
		rel = filepath.ToSlash(rel)
		if info.IsDir() {
			if rel == ".git" || strings.HasPrefix(rel, ".git/") { return filepath.SkipDir }
			return nil
		}
		if !info.Mode().IsRegular() { return fmt.Errorf("unsupported file type: %s", p) }
		if strings.HasSuffix(strings.ToLower(rel), ".acx") || strings.HasSuffix(strings.ToLower(rel), ".acx.tmp") { return nil }
		if strings.HasPrefix(rel, "../") || strings.Contains(rel, "\\") { return fmt.Errorf("unsafe project path: %s", rel) }
		return add("project/"+rel, p)
	})
	if walkErr == nil { walkErr = add("runtime/"+bin, binPath) }
	if walkErr != nil { _ = zw.Close(); _ = out.Close(); _ = os.Remove(tmp); return walkErr }
	if err := zw.Close(); err != nil { _ = out.Close(); _ = os.Remove(tmp); return err }
	if err := out.Sync(); err != nil { _ = out.Close(); _ = os.Remove(tmp); return err }
	if err := out.Close(); err != nil { _ = os.Remove(tmp); return err }
	if err := os.Rename(tmp, outputAbs); err != nil { _ = os.Remove(tmp); return err }
	fmt.Printf("Built ACX container: %s (%s/%s)\n", outputAbs, targetOS, targetArch)
	return nil
}

func withEnv(base []string, overrides map[string]string) []string {
	out := make([]string, 0, len(base)+len(overrides))
	for _, item := range base {
		key, _, ok := strings.Cut(item, "=")
		if ok {
			if _, replace := overrides[strings.ToUpper(key)]; replace { continue }
		}
		out = append(out, item)
	}
	for key, value := range overrides { out = append(out, key+"="+value) }
	return out
}
