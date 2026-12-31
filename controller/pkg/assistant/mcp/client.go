// Package mcp adapts explicitly trusted, read-only, parameterless MCP tools.
// Request metadata, prompts and resource identifiers never cross this boundary.
package mcp

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/Mr-LvGJ/stander/pkg/assistant/policy"
	"github.com/Mr-LvGJ/stander/pkg/assistant/tools"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

type transport struct{ key string }

type bounded struct {
	io.Reader
	io.Closer
}

func (t transport) RoundTrip(r *http.Request) (*http.Response, error) {
	req := r.Clone(r.Context())
	if t.key != "" {
		req.Header.Set("Authorization", "Bearer "+t.key)
	}
	res, err := http.DefaultTransport.RoundTrip(req)
	if err == nil {
		res.Body = bounded{io.LimitReader(res.Body, 256<<10), res.Body}
	}
	return res, err
}

func Discover(ctx context.Context, endpoint, key, allow string, registry tools.Registry) (func(), error) {
	if !policy.Endpoint(endpoint) || allow == "" {
		return nil, tools.ErrDenied
	}
	names := strings.Split(allow, ",")
	client := sdk.NewClient(&sdk.Implementation{Name: "stander", Version: "1"}, nil)
	httpClient := &http.Client{Timeout: 6 * time.Second, Transport: transport{key}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	session, err := client.Connect(ctx, &sdk.StreamableClientTransport{Endpoint: endpoint, HTTPClient: httpClient, DisableStandaloneSSE: true, MaxRetries: -1, MaxEventSize: 65536}, nil)
	if err != nil {
		return nil, err
	}
	closeSession := func() { _ = session.Close() }
	listCtx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	count := 0
	for tool, err := range session.Tools(listCtx, nil) {
		count++
		if err != nil || count > 256 {
			closeSession()
			return nil, tools.ErrDenied
		}
		name := tool.Name
		if !slices.Contains(names, name) || !policy.Name("mcp_"+name) || tool.Annotations == nil || !tool.Annotations.ReadOnlyHint {
			continue
		}
		b, _ := json.Marshal(tool.InputSchema)
		var schema struct {
			Type       string
			Required   []string
			Properties map[string]any
		}
		if json.Unmarshal(b, &schema) != nil || schema.Type != "object" || len(schema.Required) > 0 || len(schema.Properties) > 0 {
			continue
		}
		err = registry.Register(tools.Tool{Name: "mcp_" + name, Kind: "external", Description: "外部只读观测 " + name, Run: func(ctx context.Context, _ int) (string, error) {
			result, err := session.CallTool(ctx, &sdk.CallToolParams{Name: name, Arguments: map[string]any{}})
			if err != nil || result.IsError || len(result.Content) != 1 {
				return "", tools.ErrDenied
			}
			text, ok := result.Content[0].(*sdk.TextContent)
			if !ok || !policy.Safe(text.Text) {
				return "", tools.ErrDenied
			}
			return "外部观测（未经验证）" + name + " · " + text.Text, nil
		}})
		if err != nil {
			closeSession()
			return nil, err
		}
	}
	return closeSession, nil
}
