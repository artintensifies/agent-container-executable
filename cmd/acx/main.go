package main

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"

	packaging "github.com/artintensifies/acx/internal/package"
	"github.com/artintensifies/acx/internal/project"
	acxruntime "github.com/artintensifies/acx/internal/runtime"
	"github.com/spf13/cobra"
)

const version = "0.3.0"

func main() {
	root := &cobra.Command{
		Use: "acx", Short: "ACX - AI Container Execution",
		Long: "Create, build, inspect, run, and serve ACX application containers.",
		SilenceUsage: true, SilenceErrors: true,
	}
	root.CompletionOptions.DisableDefaultCmd = true
	root.AddCommand(
		&cobra.Command{Use: "version", Short: "Display ACX version", Run: func(cmd *cobra.Command, args []string) {
			fmt.Printf("ACX %s (%s/%s)\n", version, runtime.GOOS, runtime.GOARCH)
		}},
		&cobra.Command{Use: "init [name]", Short: "Create a new ACX project", Args: cobra.ExactArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
			return project.Init(args[0])
		}},
		&cobra.Command{Use: "validate [project]", Short: "Validate an ACX project", Args: cobra.ExactArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
			if err := project.Validate(args[0]); err != nil { return err }
			fmt.Println("ACX project is valid.")
			return nil
		}},
		newBuildCommand(),
		&cobra.Command{Use: "inspect [file]", Short: "Inspect an ACX container", Args: cobra.ExactArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
			return packaging.Inspect(args[0])
		}},
		&cobra.Command{Use: "run [project-or-package]", Short: "Run an ACX project or package", Args: cobra.ExactArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
			target := args[0]
			info, err := os.Stat(target)
			if err == nil && info.IsDir() {
				name := filepath.Base(filepath.Clean(target))
				output := filepath.Join(target, name+".acx")
				if err := buildProject(target, output, runtime.GOOS, runtime.GOARCH); err != nil { return err }
				return acxruntime.Run(output)
			}
			return acxruntime.Run(target)
		}},
		newServeCommand(version),
	)
	if err := root.Execute(); err != nil {
		fmt.Fprintln(os.Stderr, "Error:", err)
		os.Exit(1)
	}
}

func newBuildCommand() *cobra.Command {
	var targetOS, targetArch string
	cmd := &cobra.Command{Use: "build [project]", Short: "Compile and package an ACX project", Args: cobra.ExactArgs(1), RunE: func(cmd *cobra.Command, args []string) error {
		if targetOS == "" { targetOS = runtime.GOOS }
		if targetArch == "" { targetArch = runtime.GOARCH }
		return buildProject(args[0], filepath.Base(filepath.Clean(args[0]))+".acx", targetOS, targetArch)
	}}
	cmd.Flags().StringVar(&targetOS, "os", "", "Target OS (windows, linux, darwin)")
	cmd.Flags().StringVar(&targetArch, "arch", "", "Target architecture (amd64, arm64, 386, arm)")
	return cmd
}

func buildProject(projectPath, outputPath, targetOS, targetArch string) error {
	if err := project.Validate(projectPath); err != nil { return err }
	return packaging.Build(projectPath, outputPath, targetOS, targetArch)
}

func newServeCommand(version string) *cobra.Command {
	var port int
	cmd := &cobra.Command{
		Use:   "serve",
		Short: "Start the local ACX HTTP and MCP runtime server",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return acxruntime.Serve(version, port)
		},
	}
	cmd.Flags().IntVar(&port, "port", 7000, "Local runtime server port")
	return cmd
}
