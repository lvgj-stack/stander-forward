package mcp

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Mr-LvGJ/stander/pkg/assistant/tools"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestMCPDiscovery(t *testing.T) {
	server := sdk.NewServer(&sdk.Implementation{Name: "test", Version: "1"}, nil)
	for _, name := range []string{"health", "unlisted", "mutate"} {
		sdk.AddTool(server, &sdk.Tool{Name: name, Annotations: &sdk.ToolAnnotations{ReadOnlyHint: name != "mutate"}}, func(ctx context.Context, req *sdk.CallToolRequest, in struct{}) (*sdk.CallToolResult, any, error) {
			return &sdk.CallToolResult{Content: []sdk.Content{&sdk.TextContent{Text: "正常"}}}, nil, nil
		})
	}
	srv := httptest.NewServer(sdk.NewStreamableHTTPHandler(func(*http.Request) *sdk.Server { return server }, nil))
	defer srv.Close()
	r := tools.Registry{}
	closeTools, err := Discover(context.Background(), srv.URL, "", "health,mutate", r)
	if err != nil {
		t.Fatal(err)
	}
	defer closeTools()
	if len(r) != 1 || r["mcp_health"].Run == nil {
		t.Fatal(r.Names())
	}
	text, err := r["mcp_health"].Run(context.Background(), 0)
	if err != nil || text == "" {
		t.Fatal(err)
	}
}
