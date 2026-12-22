package nextjs

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestDiscoverMethodsAppRouter(t *testing.T) {
	source := `export async function GET() {}
export const POST = async () => ({ ok: true })
export function DELETE() {}`
	got := discoverMethods(source, "app")
	if len(got) != 3 || got[0] != "DELETE" || got[1] != "GET" || got[2] != "POST" {
		t.Fatalf("unexpected methods: %#v", got)
	}
}

func TestDiscoverMethodsPagesRouter(t *testing.T) {
	source := `if (req.method === "GET") return
switch (req.method) {
case "POST":
case "DELETE":
}`
	got := discoverMethods(source, "pages")
	if len(got) != 3 || got[0] != "DELETE" || got[1] != "GET" || got[2] != "POST" {
		t.Fatalf("unexpected methods: %#v", got)
	}
}

func TestRoutePath(t *testing.T) {
	cases := []struct{ file, kind, want string }{
		{"route.ts", "app", "/api"},
		{"users/route.ts", "app", "/api/users"},
		{"users/[id]/route.ts", "app", "/api/users/{id}"},
		{"index.ts", "pages", "/api"},
		{"users/[id].ts", "pages", "/api/users/{id}"},
	}
	for _, tc := range cases {
		if got := routePath(tc.file, tc.kind); got != tc.want {
			t.Errorf("routePath(%q, %q) = %q, want %q", tc.file, tc.kind, got, tc.want)
		}
	}
}

func TestGenerateOpenAPIFromNextRoutes(t *testing.T) {
	root := t.TempDir()
	route := filepath.Join(root, "app", "api", "users", "[id]", "route.ts")
	if err := os.MkdirAll(filepath.Dir(route), 0755); err != nil { t.Fatal(err) }
	source := "export async function GET() { return Response.json({ ok: true }) }\nexport async function DELETE() {}\n"
	if err := os.WriteFile(route, []byte(source), 0644); err != nil { t.Fatal(err) }
	document, count, err := generateOpenAPI(root)
	if err != nil { t.Fatal(err) }
	if count != 2 { t.Fatalf("got %d operations, want 2", count) }
	paths, ok := document["paths"].(map[string]any)
	if !ok { t.Fatal("generated document has no paths") }
	pathItem, ok := paths["/api/users/{id}"].(map[string]any)
	if !ok { t.Fatalf("missing generated route: %#v", paths) }
	if _, ok := pathItem["get"]; !ok { t.Fatal("GET operation missing") }
	if _, ok := pathItem["delete"]; !ok { t.Fatal("DELETE operation missing") }
	getOperation := pathItem["get"].(map[string]any)
	if _, ok := getOperation["responses"]; !ok { t.Fatal("response definition missing") }
	if _, ok := pathItem["parameters"]; ok { t.Fatal("parameters should be attached to the operation, not path item") }
	if _, ok := pathItem["get"].(map[string]any)["parameters"]; !ok { t.Fatal("path parameter schema missing") }
	if _, err := json.Marshal(document); err != nil { t.Fatalf("generated document is not JSON serializable: %v", err) }
}
