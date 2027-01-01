package tools

import (
	"context"
	"errors"
	"sync"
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

func TestMCPConnectionPool_FastPathRespectsMaxIdleTime(t *testing.T) {
	t.Parallel()

	srv := server.NewMCPServer("shortidle", "1.0.0", server.WithToolCapabilities(true))
	srv.AddTool(mcp.NewTool("ping"), func(_ context.Context, _ mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		return mcp.NewToolResultText("pong"), nil
	})

	pool := NewMCPConnectionPool(&ConnectionPoolConfig{
		MaxIdleTime:         10 * time.Second,
		MaxRetries:          1,
		HealthCheckInterval: 30 * time.Second,
		MaxErrorCount:       3,
		ReconnectDelay:      time.Second,
	}, false, nil, nil)
	defer func() { _ = pool.Close() }()

	cfg := config.MCPServerConfig{Type: "inprocess", InProcessServer: srv}
	conn1, err := pool.GetConnection(t.Context(), "shortidle", cfg)
	if err != nil {
		t.Fatalf("GetConnection: %v", err)
	}

	// Idle 20s: below HealthCheckInterval (30s) but above MaxIdleTime (10s).
	conn1.mu.Lock()
	conn1.lastUsed = time.Now().Add(-20 * time.Second)
	conn1.mu.Unlock()

	conn2, err := pool.GetConnectionWithHealthCheck(t.Context(), "shortidle", cfg)
	if err != nil {
		t.Fatalf("GetConnectionWithHealthCheck: %v", err)
	}
	if conn2 == conn1 {
		t.Fatalf("expected connection idle past MaxIdleTime to be replaced")
	}
}

func TestMCPConnectionPool_ProbeDoesNotReturnClosedReplacedConnection(t *testing.T) {
	t.Parallel()

	srv := server.NewMCPServer("racy", "1.0.0", server.WithToolCapabilities(true))
	srv.AddTool(mcp.NewTool("ping"), func(_ context.Context, _ mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		return mcp.NewToolResultText("pong"), nil
	})

	pool := NewMCPConnectionPool(&ConnectionPoolConfig{
		MaxIdleTime:         5 * time.Minute,
		MaxRetries:          1,
		HealthCheckInterval: 10 * time.Second,
		MaxErrorCount:       3,
		ReconnectDelay:      time.Second,
	}, false, nil, nil)
	defer func() { _ = pool.Close() }()

	cfg := config.MCPServerConfig{Type: "inprocess", InProcessServer: srv}
	conn1, err := pool.GetConnection(t.Context(), "racy", cfg)
	if err != nil {
		t.Fatalf("GetConnection: %v", err)
	}

	// Force both callers into the stale-probe path.
	conn1.mu.Lock()
	conn1.lastUsed = time.Now().Add(-time.Minute)
	conn1.mu.Unlock()

	firstInProbe := make(chan struct{})
	releaseFirst := make(chan struct{})
	var callNum atomic.Int32
	conn1.client = &racyProbeClient{
		MCPClient: conn1.client,
		onList: func(ctx context.Context, inner client.MCPClient, req mcp.ListToolsRequest) (*mcp.ListToolsResult, error) {
			if callNum.Add(1) == 1 {
				close(firstInProbe)
				<-releaseFirst
				return inner.ListTools(ctx, req)
			}
			return nil, errors.New("probe failure")
		},
	}

	var (
		wg   sync.WaitGroup
		gotA *MCPConnection
		errA error
		gotB *MCPConnection
		errB error
	)
	wg.Go(func() {
		gotA, errA = pool.GetConnectionWithHealthCheck(t.Context(), "racy", cfg)
	})

	<-firstInProbe
	// Caller B probes conn1, fails, closes conn1, and installs a replacement.
	gotB, errB = pool.GetConnectionWithHealthCheck(t.Context(), "racy", cfg)
	close(releaseFirst)
	wg.Wait()

	if errA != nil || errB != nil {
		t.Fatalf("errors: A=%v B=%v", errA, errB)
	}
	if gotB == conn1 {
		t.Fatalf("caller B expected replacement connection, got old conn1")
	}
	if gotA == conn1 {
		t.Fatalf("caller A returned closed conn1 after caller B replaced it")
	}
	if gotA != gotB {
		t.Fatalf("caller A expected replacement conn %p, got %p", gotB, gotA)
	}
}

type racyProbeClient struct {
	client.MCPClient
	onList func(context.Context, client.MCPClient, mcp.ListToolsRequest) (*mcp.ListToolsResult, error)
}

func (c *racyProbeClient) ListTools(ctx context.Context, req mcp.ListToolsRequest) (*mcp.ListToolsResult, error) {
	return c.onList(ctx, c.MCPClient, req)
}

func TestMCPToolManager_ConcurrentAddServerAndGetToolsRaceFree(t *testing.T) {
	t.Parallel()

	mkServer := func(name, toolName string) *server.MCPServer {
		srv := server.NewMCPServer(name, "1.0.0", server.WithToolCapabilities(true))
		srv.AddTool(mcp.NewTool(toolName), func(_ context.Context, _ mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return mcp.NewToolResultText("ok"), nil
		})
		return srv
	}

	mgr := NewMCPToolManager()
	defer func() { _ = mgr.Close() }()

	mgr.SetOnToolsChanged(func() {
		_ = mgr.GetTools()
	})

	s1 := mkServer("s1", "t1")
	s2 := mkServer("s2", "t2")

	var wg sync.WaitGroup
	errs := make(chan error, 3)

	// Two distinct servers added concurrently + one duplicate of "s1".
	wg.Go(func() {
		_, err := mgr.AddServer(t.Context(), "s1", config.MCPServerConfig{Type: "inprocess", InProcessServer: s1})
		errs <- err
	})
	wg.Go(func() {
		_, err := mgr.AddServer(t.Context(), "s1", config.MCPServerConfig{Type: "inprocess", InProcessServer: s1})
		errs <- err
	})
	wg.Go(func() {
		_, err := mgr.AddServer(t.Context(), "s2", config.MCPServerConfig{Type: "inprocess", InProcessServer: s2})
		errs <- err
	})
	wg.Wait()
	close(errs)

	var okCount, errCount int
	for err := range errs {
		if err == nil {
			okCount++
		} else {
			errCount++
		}
	}
	if okCount != 2 || errCount != 1 {
		t.Fatalf("ok=%d err=%d, want ok=2 err=1 (s1 once, s2 once, duplicate s1 rejected)", okCount, errCount)
	}
	if got := len(mgr.GetTools()); got != 2 {
		t.Fatalf("GetTools() = %d, want 2", got)
	}
	// Verify s1's live connection was not closed by the rejected duplicate.
	if _, err := mgr.ExecuteTool(t.Context(), "s1__t1", "{}"); err != nil {
		t.Fatalf("ExecuteTool(s1__t1) after duplicate rejection failed: %v", err)
	}
}
