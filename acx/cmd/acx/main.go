package main

import (
	"fmt"
	"os"
	"path/filepath"

	packaging "github.com/artintensifies/acx/internal/package"
	"github.com/artintensifies/acx/internal/project"
	acxruntime "github.com/artintensifies/acx/internal/runtime"
	"github.com/spf13/cobra"
)

const version = "0.1.0"

func main() {
	root := &cobra.Command{
		Use:           "acx",
		Short:         "ACX - Agentic Container Executable",
		Long:          "A portable, secure, high-performance execution runtime for AI application capabilities.",
		SilenceUsage:  true,
		SilenceErrors: true,
	}

	root.AddCommand(
		&cobra.Command{
			Use:   "version",
			Short: "Display ACX version",
			Run: func(cmd *cobra.Command, args []string) {
				fmt.Printf("ACX %s\n", version)
			},
		},
		&cobra.Command{
			Use:   "init [name]",
			Short: "Initialize a new ACX project",
			Args:  cobra.ExactArgs(1),
			RunE: func(cmd *cobra.Command, args []string) error {
				return project.Init(args[0])
			},
		},
		&cobra.Command{
			Use:   "validate [path]",
			Short: "Validate an ACX project",
			Args:  cobra.ExactArgs(1),
			RunE: func(cmd *cobra.Command, args []string) error {
				if err := project.Validate(args[0]); err != nil {
					return err
				}

				fmt.Println("ACX project is valid.")
				return nil
			},
		},
		&cobra.Command{
			Use:   "build [path]",
			Short: "Build an ACX container",
			Args:  cobra.ExactArgs(1),
			RunE: func(cmd *cobra.Command, args []string) error {
				projectPath := args[0]

				if err := project.Validate(projectPath); err != nil {
					return err
				}

				name := filepath.Base(filepath.Clean(projectPath))
				output := name + ".acx"

				return packaging.Build(projectPath, output)
			},
		},
		&cobra.Command{
			Use:   "inspect [file]",
			Short: "Inspect an ACX container",
			Args:  cobra.ExactArgs(1),
			RunE: func(cmd *cobra.Command, args []string) error {
				return packaging.Inspect(args[0])
			},
		},
		&cobra.Command{
			Use:   "run [file]",
			Short: "Run an ACX container",
			Args:  cobra.ExactArgs(1),
			RunE: func(cmd *cobra.Command, args []string) error {
				return acxruntime.Run(args[0])
			},
		},
	)

	if err := root.Execute(); err != nil {
		fmt.Fprintln(os.Stderr, "Error:", err)
		os.Exit(1)
	}
}
