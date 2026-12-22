package main

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/artintensifies/acx/internal/nextjs"
	packaging "github.com/artintensifies/acx/internal/package"
	"github.com/artintensifies/acx/internal/project"
	acxruntime "github.com/artintensifies/acx/internal/runtime"
	openapi "github.com/artintensifies/acx/internal/openapi"
	"github.com/spf13/cobra"
)

const version = "0.3.0"

func main() {
	root := &cobra.Command{Use: "acx", Short: "ACX - AI Container Execution", Long: "Create, import, build, inspect, run, and host ACX application containers.", SilenceUsage: true, SilenceErrors: true}
	root.CompletionOptions.DisableDefaultCmd = true
	root.AddCommand(
		&cobra.Command{Use: "version", Short: "Display ACX version", Run: func(cmd *cobra.Command, args []string) { fmt.Printf("ACX %s (%s/%s)\n", version, runtime.GOOS, runtime.GOARCH) }},
		&cobra.Command{Use: "init [name]", Short: "Create a native MCP container project", Args: cobra.MaximumNArgs(1), RunE: func(cmd *cobra.Command, args []string) error { return project.InitInteractive(args) }},
		&cobra.Command{Use: "nextjs", Short: "Generate an MCP container from the current Next.js project", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, args []string) error { return nextjs.Init(".") }},
		newAuthCommand(),
		&cobra.Command{Use: "import [openapi-file]", Short: "Import an OpenAPI 3.x specification", Args: cobra.ExactArgs(1), RunE: func(cmd *cobra.Command, args []string) error { projectPath := "."; if _, err := os.Stat(filepath.Join(".acx", "acx.toml")); err == nil { projectPath = ".acx" }; return openapi.Import(projectPath, args[0]) }},
		&cobra.Command{Use: "validate [project]", Short: "Validate an ACX container project", Args: cobra.ExactArgs(1), RunE: func(cmd *cobra.Command, args []string) error { resolved, err := resolveProject(args[0]); if err != nil { return err }; if err := project.Validate(resolved); err != nil { return err }; fmt.Println("ACX container project is valid."); return nil }},
		newBuildCommand(),
		&cobra.Command{Use: "inspect [file]", Short: "Inspect an ACX container", Args: cobra.ExactArgs(1), RunE: func(cmd *cobra.Command, args []string) error { return packaging.Inspect(args[0]) }},
		&cobra.Command{Use: "run [file]", Short: "Run an ACX application directly", Args: cobra.ExactArgs(1), RunE: func(cmd *cobra.Command, args []string) error { return acxruntime.Run(args[0]) }},
		newServeCommand(version),
		&cobra.Command{Use: "dev", Short: "Build and run the current ACX project", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, args []string) error { if err := loadProjectEnv(); err != nil { return err }; output, err := defaultBuildOutput("."); if err != nil { return err }; if err := buildProject(".", output, runtime.GOOS, runtime.GOARCH); err != nil { return err }; return acxruntime.Run(output) }},
	)
	if err := root.Execute(); err != nil { fmt.Fprintln(os.Stderr, "Error:", err); os.Exit(1) }
}

func loadProjectEnv() error {
	path := ".env.local"
	if _, err := os.Stat(filepath.Join(".", "acx.toml")); err == nil { path = filepath.Join("..", ".env.local") }
	raw, err := os.ReadFile(path)
	if os.IsNotExist(err) { return nil }
	if err != nil { return fmt.Errorf("read project environment: %w", err) }
	for _, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") { continue }
		key, value, ok := strings.Cut(line, "=")
		if !ok { continue }
		key, value = strings.TrimSpace(key), strings.TrimSpace(value)
		if key == "" || os.Getenv(key) != "" { continue }
		if len(value) >= 2 && ((value[0] == '"' && value[len(value)-1] == '"') || (value[0] == '\'' && value[len(value)-1] == '\'')) {
			value = value[1:len(value)-1]
		}
		_ = os.Setenv(key, value)
	}
	return nil
}

func newBuildCommand() *cobra.Command {
	var targetOS, targetArch string
	cmd := &cobra.Command{Use: "build [project]", Short: "Validate, compile and package an ACX container", Args: cobra.ExactArgs(1), RunE: func(cmd *cobra.Command, args []string) error { if targetOS == "" { targetOS = runtime.GOOS }; if targetArch == "" { targetArch = runtime.GOARCH }; return buildProject(args[0], "", targetOS, targetArch) }}
	cmd.Flags().StringVar(&targetOS, "os", "", "Target OS (windows, linux, darwin)")
	cmd.Flags().StringVar(&targetArch, "arch", "", "Target architecture (amd64, arm64, 386, arm)")
	return cmd
}

func resolveProject(projectPath string) (string, error) {
	if err := project.Validate(projectPath); err == nil { return projectPath, nil }
	nested := filepath.Join(projectPath, ".acx")
	if err := project.Validate(nested); err == nil { return nested, nil }
	return projectPath, project.Validate(projectPath)
}

func buildProject(projectPath, outputPath, targetOS, targetArch string) error {
	resolved, err := resolveProject(projectPath)
	if err != nil { return err }
	if outputPath == "" {
		absResolved, absErr := filepath.Abs(resolved)
		if absErr != nil { return absErr }
		if filepath.Base(absResolved) == ".acx" {
			projectRoot := filepath.Dir(absResolved)
			outputPath = filepath.Join(filepath.Dir(projectRoot), filepath.Base(projectRoot)+".acx")
		}
	}
	return packaging.Build(resolved, outputPath, targetOS, targetArch)
}

func newServeCommand(version string) *cobra.Command {
	var port int
	var packagePath string
	cmd := &cobra.Command{Use: "serve", Short: "Host an MCP container over Streamable HTTP", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, args []string) error { if packagePath == "" { packagePath = "." }; return acxruntime.ServeContainer(version, port, packagePath) }}
	cmd.Flags().IntVar(&port, "port", 7000, "Local runtime server port")
	cmd.Flags().StringVarP(&packagePath, "file", "f", "", "ACX package or directory to host")
	return cmd
}


func newAuthCommand() *cobra.Command {
	authCmd := &cobra.Command{Use: "auth", Short: "Configure authentication integrations"}
	setupCmd := &cobra.Command{Use: "setup", Short: "Configure an authentication integration"}
	var issuer, resource, scopeList string
	betterAuthCmd := &cobra.Command{
		Use: "better-auth",
		Short: "Configure Better Auth OAuth token verification for the ACX MCP resource",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			scopes := []string{}
			for _, scope := range strings.Split(scopeList, ",") {
				if value := strings.TrimSpace(scope); value != "" { scopes = append(scopes, value) }
			}
			return nextjs.SetupBetterAuth(".", issuer, resource, scopes)
		},
	}
	betterAuthCmd.Flags().StringVar(&issuer, "issuer", "", "Better Auth issuer URL (or BETTER_AUTH_URL)")
	betterAuthCmd.Flags().StringVar(&resource, "resource", "", "Public ACX MCP resource URL (or ACX_MCP_RESOURCE)")
	betterAuthCmd.Flags().StringVar(&scopeList, "scopes", "openid,profile,offline_access", "Comma-separated OAuth scopes advertised by the resource")
	setupCmd.AddCommand(betterAuthCmd)
	authCmd.AddCommand(setupCmd)
	return authCmd
}


func defaultBuildOutput(projectPath string) (string, error) {
	resolved, err := resolveProject(projectPath)
	if err != nil { return "", err }
	absResolved, err := filepath.Abs(resolved)
	if err != nil { return "", err }
	if filepath.Base(absResolved) != ".acx" { return "", nil }
	projectRoot := filepath.Dir(absResolved)
	return filepath.Join(filepath.Dir(projectRoot), filepath.Base(projectRoot)+".acx"), nil
}
