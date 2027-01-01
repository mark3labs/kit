package tools

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mark3labs/kit/internal/config"
	"github.com/mark3labs/mcp-go/client"
	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
)

func TestMCPConnectionPool_HotPathSkipsProactiveListTools(t *testing.T) {
	t.Parallel()

	srv := server.NewMCPServer("fast", "1.0.0", server.WithToolCapabilities(true))
	srv.AddTool(mcp.NewTool("ping"), func(_ context.Context, _ mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		return mcp.NewToolResultText("pong"), nil
	})

	pool := NewMCPConnectionPool(&ConnectionPoolConfig{
		MaxIdleTime:         5 * time.Minute,
		MaxRetries:          1,
		HealthCheckInterval: 30 * time.Second,
		MaxErrorCount:       3,
		ReconnectDelay:      time.Second,
	}, false, nil, nil)
	defer func() { _ = pool.Close() }()

	cfg := config.MCPServerConfig{Type: "inprocess", InProcessServer: srv}
	conn1, err := pool.GetConnection(t.Context(), "fast", cfg)
	if err != nil {
		t.Fatalf("GetConnection: %v", err)
	}

	// Replace the underlying client wrapper with a spy that counts ListTools calls.
	var listCalls atomic.Int32
	origClient := conn1.client
	conn1.client = &listToolsCountingClient{MCPClient: origClient, listCalls: &listCalls}

	// Within HealthCheckInterval, GetConnectionWithHealthCheck must reuse the
	// healthy connection directly without issuing a proactive ListTools RPC.
	got, err := pool.GetConnectionWithHealthCheck(t.Context(), "fast", cfg)
	if err != nil {
		t.Fatalf("GetConnectionWithHealthCheck (hot): %v", err)
	}
	if got != conn1 {
		t.Fatalf("expected same connection on hot reuse")
	}
	if n := listCalls.Load(); n != 0 {
		t.Fatalf("hot reuse called ListTools %d time(s), want 0", n)
	}

	// Once idle longer than HealthCheckInterval (but within MaxIdleTime),
	// GetConnectionWithHealthCheck probes with ListTools once.
	conn1.mu.Lock()
	conn1.lastUsed = time.Now().Add(-time.Minute)
	conn1.mu.Unlock()

	got, err = pool.GetConnectionWithHealthCheck(t.Context(), "fast", cfg)
	if err != nil {
		t.Fatalf("GetConnectionWithHealthCheck (stale): %v", err)
	}
	if got != conn1 {
		t.Fatalf("expected same healthy connection after stale probe")
	}
	if n := listCalls.Load(); n != 1 {
		t.Fatalf("stale probe called ListTools %d time(s), want 1", n)
	}
}

type listToolsCountingClient struct {
	client.MCPClient
	listCalls *atomic.Int32
}

func (c *listToolsCountingClient) ListTools(ctx context.Context, req mcp.ListToolsRequest) (*mcp.ListToolsResult, error) {
	c.listCalls.Add(1)
	return c.MCPClient.ListTools(ctx, req)
}
