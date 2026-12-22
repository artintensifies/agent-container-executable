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
		&cobra.Command{Use: "import [openapi-file]", Short: "Import an OpenAPI 3.x specification", Args: cobra.ExactArgs(1), RunE: func(cmd *cobra.Command, args []string) error { projectPath := "."; if _, err := os.Stat(filepath.Join(".acx", "acx.toml")); err == nil { projectPath = ".acx" }; return openapi.Import(projectPath, args[0]) }},
		&cobra.Command{Use: "validate [project]", Short: "Validate an ACX container project", Args: cobra.ExactArgs(1), RunE: func(cmd *cobra.Command, args []string) error { resolved, err := resolveProject(args[0]); if err != nil { return err }; if err := project.Validate(resolved); err != nil { return err }; fmt.Println("ACX container project is valid."); return nil }},
		newBuildCommand(),
		&cobra.Command{Use: "inspect [file]", Short: "Inspect an ACX container", Args: cobra.ExactArgs(1), RunE: func(cmd *cobra.Command, args []string) error { return packaging.Inspect(args[0]) }},
		&cobra.Command{Use: "run [file]", Short: "Run an ACX application directly", Args: cobra.ExactArgs(1), RunE: func(cmd *cobra.Command, args []string) error { return acxruntime.Run(args[0]) }},
		newServeCommand(version),
		newAuthCommand(),
		&cobra.Command{Use: "dev", Short: "Build and run the current ACX project", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, args []string) error { name := filepath.Base(filepath.Clean(".")); output := name + ".acx"; if err := buildProject(".", output, runtime.GOOS, runtime.GOARCH); err != nil { return err }; return acxruntime.Run(output) }},
	)
	if err := root.Execute(); err != nil { fmt.Fprintln(os.Stderr, "Error:", err); os.Exit(1) }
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
	if outputPath == "" && filepath.Base(resolved) == ".acx" {
		outputPath = filepath.Join(filepath.Dir(resolved), filepath.Base(filepath.Dir(resolved))+".acx")
	}
	return packaging.Build(resolved, outputPath, targetOS, targetArch)
}


func newAuthCommand() *cobra.Command {
	cmd := &cobra.Command{Use: "auth", Short: "Configure application authentication for ACX"}
	setup := &cobra.Command{
		Use: "setup <provider>",
		Short: "Detect and configure an existing authentication provider",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if args[0] != "better-auth" {
				return fmt.Errorf("unsupported auth provider %q; supported provider: better-auth", args[0])
			}
			integration, err := nextjs.SetupBetterAuth(".")
			if err != nil {
				return err
			}
			fmt.Printf("Configured Better Auth OAuth for ACX.\\nIssuer: %s\\nResource: %s\\n", integration.Issuer, integration.Resource)
			fmt.Println("Incoming OAuth bearer tokens will be forwarded to the upstream API; the API remains responsible for validating them.")
			if strings.Contains(integration.Issuer, "localhost") || strings.Contains(integration.Issuer, "127.0.0.1") {
				fmt.Println("Warning: remote MCP clients cannot reach a localhost OAuth issuer; use a public HTTPS BETTER_AUTH_URL.")
			}
			return nil
		},
	}
	cmd.AddCommand(setup)
	return cmd
}

func newServeCommand(version string) *cobra.Command {
	var port int
	var packagePath string
	cmd := &cobra.Command{Use: "serve", Short: "Host an MCP container over Streamable HTTP", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, args []string) error { if packagePath == "" { packagePath = "." }; return acxruntime.ServeContainer(version, port, packagePath) }}
	cmd.Flags().IntVar(&port, "port", 7000, "Local runtime server port")
	cmd.Flags().StringVarP(&packagePath, "file", "f", "", "ACX package or directory to host")
	return cmd
}
