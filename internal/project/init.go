package project

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

var validName = regexp.MustCompile("^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$")

func InitInteractive(args []string) error {
	reader := bufio.NewReader(os.Stdin)
	name := ""
	if len(args) > 0 { name = strings.TrimSpace(args[0]) }
	if name == "" {
		fmt.Print("Container name: ")
		value, err := reader.ReadString('\n')
		if err != nil && len(value) == 0 { return fmt.Errorf("read container name: %w", err) }
		name = strings.TrimSpace(value)
	}
	if !validName.MatchString(name) || name == "." || name == ".." {
		return fmt.Errorf("invalid container name %q: use 1-64 letters, numbers, dots, underscores or hyphens", name)
	}
	fmt.Println("Container protocol:")
	fmt.Println("  1) MCP")
	fmt.Println("  2) UCP (not available yet)")
	fmt.Print("Select protocol [1]: ")
	choice, err := reader.ReadString('\n')
	if err != nil && len(choice) == 0 { return fmt.Errorf("read protocol selection: %w", err) }
	switch strings.ToLower(strings.TrimSpace(choice)) {
	case "", "1", "mcp":
	case "2", "ucp":
		return fmt.Errorf("UCP containers are not supported yet; select MCP")
	default:
		return fmt.Errorf("invalid protocol selection; select 1 for MCP")
	}
	root := filepath.Clean(name)
	if _, err := os.Stat(root); err == nil {
		return fmt.Errorf("directory already exists: %s", root)
	} else if !os.IsNotExist(err) { return fmt.Errorf("check project directory: %w", err) }
	if err := os.MkdirAll(filepath.Join(root, "client", "capabilities"), 0755); err != nil {
		return fmt.Errorf("create project directory: %w", err)
	}
	manifest := fmt.Sprintf("name = %q\nformat_version = 1\nprotocol = \"mcp\"\ndescription = \"ACX MCP application container\"\n\n[client]\nentrypoint = \"client/capabilities\"\n", name)
	entry := strings.Join([]string{
		"package main",
		"",
		"import (",
		"\t\"context\"",
		"\t\"log\"",
		"\t\"os\"",
		"",
		"\t\"github.com/modelcontextprotocol/go-sdk/mcp\"",
		")",
		"",
		"type EchoArgs struct {",
		"\tMessage string " + string(rune(96)) + "json:\"message\"" + string(rune(96)),
		"}",
		"",
		"func echo(ctx context.Context, req *mcp.CallToolRequest, args EchoArgs) (*mcp.CallToolResult, any, error) {",
		"\treturn &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: args.Message}}}, nil, nil",
		"}",
		"",
		"func main() {",
		"\tserver := mcp.NewServer(&mcp.Implementation{Name: " + fmt.Sprintf("%q", name) + ", Version: \"0.1.0\"}, nil)",
		"\tmcp.AddTool(server, &mcp.Tool{Name: \"echo\", Description: \"Returns the supplied message.\"}, echo)",
		"\tif err := server.Run(context.Background(), &mcp.StdioTransport{}); err != nil {",
		"\t\tlog.New(os.Stderr, \"acx-container: \", log.LstdFlags).Print(err)",
		"\t\tos.Exit(1)",
		"\t}",
		"}",
		"",
	}, "\n")
	files := map[string]string{
		"acx.toml": manifest,
		"go.mod": "module acx.local/" + name + "\n\ngo 1.26.4\n\nrequire github.com/modelcontextprotocol/go-sdk v1.9.1\n",
		"client/capabilities/main.go": entry,
	}
	for rel, body := range files {
		if err := os.WriteFile(filepath.Join(root, filepath.FromSlash(rel)), []byte(body), 0644); err != nil {
			_ = os.RemoveAll(root)
			return fmt.Errorf("write %s: %w", rel, err)
		}
	}
	fmt.Printf("Initialized MCP container: %s\n", name)
	fmt.Printf("Next: cd %s && acx build .\n", name)
	return nil
}
