package tools

import (
	"context"
	"fmt"
	"maps"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/mark3labs/kit/internal/config"
	"github.com/mark3labs/kit/internal/httpclient"
	"github.com/mark3labs/mcp-go/client"
	"github.com/mark3labs/mcp-go/client/transport"
	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"
)

// ConnectionPoolConfig defines configuration parameters for the MCP connection pool.
// It controls connection lifecycle, health checking, and error handling behaviors.
type ConnectionPoolConfig struct {
	UserAgent           string
	MaxIdleTime         time.Duration // Maximum time a connection can remain idle before being marked unhealthy
	MaxRetries          int           // Maximum number of retry attempts for failed operations
	HealthCheckInterval time.Duration // Interval between background health checks of all connections
	MaxErrorCount       int           // Maximum consecutive errors before marking a connection unhealthy
	ReconnectDelay      time.Duration // Delay before attempting to reconnect after connection failure
}

// DefaultConnectionPoolConfig returns a connection pool configuration with sensible defaults.
// Default values: 5 minute max idle time, 3 retries, 30 second health check interval,
// 3 max errors before marking unhealthy, and 2 second reconnect delay.
// These defaults are suitable for most MCP server deployments.
func DefaultConnectionPoolConfig() *ConnectionPoolConfig {
	return &ConnectionPoolConfig{
		MaxIdleTime:         5 * time.Minute,
		MaxRetries:          3,
		HealthCheckInterval: 30 * time.Second,
		MaxErrorCount:       3,
		ReconnectDelay:      2 * time.Second,
	}
}

// MCPConnection represents a single MCP client connection with health tracking and metadata.
// It wraps an MCP client and maintains state about connection health, usage patterns,
// and error history. Access to connection state is protected by a read-write mutex
// for thread-safe concurrent access.
type MCPConnection struct {
	client       client.MCPClient
	serverName   string
	serverConfig config.MCPServerConfig
	initResult   *mcp.InitializeResult // captured at handshake; nil before initialize
	lastUsed     time.Time
	isHealthy    bool
	errorCount   int
	lastError    error
	mu           sync.RWMutex
}

// MCPConnectionPool manages a pool of MCP client connections with automatic health checking,
// connection reuse, and failure recovery. It provides thread-safe connection management
// across multiple MCP servers, automatically handling connection lifecycle including
// creation, health monitoring, and cleanup. The pool runs background health checks
// to proactively identify and remove unhealthy connections.
type MCPConnectionPool struct {
	connections       map[string]*MCPConnection
	config            *ConnectionPoolConfig
	mu                sync.RWMutex
	ctx               context.Context
	cancel            context.CancelFunc
	debug             bool
	debugLogger       DebugLogger
	oauthFlow         *OAuthFlowRunner
	tokenStoreFactory TokenStoreFactory // custom factory for per-server token stores (nil = default FileTokenStore)
}

// NewMCPConnectionPool creates a new MCP connection pool with the specified configuration.
// If config is nil, default configuration values will be used. The pool starts a background
// goroutine for periodic health checks that runs until Close is called.
// Thread-safe for concurrent use immediately after creation.
func NewMCPConnectionPool(config *ConnectionPoolConfig, debug bool, authHandler MCPAuthHandler, tokenStoreFactory TokenStoreFactory) *MCPConnectionPool {
	if config == nil {
		config = DefaultConnectionPoolConfig()
	}

	snapshot := *config
	config = &snapshot
	ctx, cancel := context.WithCancel(context.Background())
	pool := &MCPConnectionPool{
		connections:       make(map[string]*MCPConnection),
		config:            config,
		ctx:               ctx,
		cancel:            cancel,
		debug:             debug,
		tokenStoreFactory: tokenStoreFactory,
	}

	if authHandler != nil {
		pool.oauthFlow = NewOAuthFlowRunner(authHandler)
	}

	go pool.startHealthCheck()
	return pool
}

// SetDebugLogger sets the debug logger for the connection pool.
// The logger will be used to output detailed information about connection lifecycle,
// health checks, and error conditions. Thread-safe and can be called at any time.
func (p *MCPConnectionPool) SetDebugLogger(logger DebugLogger) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.debugLogger = logger
}

// GetConnection retrieves or creates a connection for the specified MCP server.
// If a healthy, non-idle connection exists in the pool, it will be reused.
// Otherwise, a new connection is created and added to the pool.
// Returns an error if connection creation or initialization fails.
// Thread-safe for concurrent calls.
func (p *MCPConnectionPool) GetConnection(ctx context.Context, serverName string, serverConfig config.MCPServerConfig) (*MCPConnection, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	if conn, exists := p.connections[serverName]; exists {
		conn.mu.RLock()
		isHealthy := conn.isHealthy && time.Since(conn.lastUsed) < p.config.MaxIdleTime
		conn.mu.RUnlock()

		if isHealthy {
			conn.mu.Lock()
			conn.lastUsed = time.Now()
			conn.mu.Unlock()
			if p.debugLogger != nil && p.debugLogger.IsDebugEnabled() {
				p.debugLogger.LogDebug(fmt.Sprintf("[POOL] Reusing connection for %s", serverName))
			}
			return conn, nil
		} else {
			if p.debugLogger != nil && p.debugLogger.IsDebugEnabled() {
				p.debugLogger.LogDebug(fmt.Sprintf("[POOL] Connection %s unhealthy, removing", serverName))
			}
			_ = conn.client.Close()
			delete(p.connections, serverName)
		}
	}

	if p.debugLogger != nil && p.debugLogger.IsDebugEnabled() {
		p.debugLogger.LogDebug(fmt.Sprintf("[POOL] Creating new connection for %s", serverName))
	}
	conn, err := p.createConnection(ctx, serverName, serverConfig)
	if err != nil {
		return nil, fmt.Errorf("failed to create connection for %s: %w", serverName, err)
	}

	p.connections[serverName] = conn
	return conn, nil
}

// GetConnectionWithHealthCheck retrieves a healthy connection for the server,
// avoiding an extra RPC round-trip on the hot path. Connections within
// MaxIdleTime that have not been marked unhealthy are reused immediately; a
// stale or errored connection is proactively probed (outside p.mu so parallel
// tool calls across servers are never serialized) before deciding whether to
// reuse or replace it.
// Thread-safe for concurrent calls.
func (p *MCPConnectionPool) GetConnectionWithHealthCheck(ctx context.Context, serverName string, serverConfig config.MCPServerConfig) (*MCPConnection, error) {
	p.mu.RLock()
	conn, exists := p.connections[serverName]
	p.mu.RUnlock()

	if exists {
		conn.mu.RLock()
		healthy := conn.isHealthy
		idle := time.Since(conn.lastUsed)
		conn.mu.RUnlock()

		// Fast path: recently used healthy connection within both
		// HealthCheckInterval and MaxIdleTime — reuse directly without an extra
		// tools/list round-trip or taking the pool write lock.
		if healthy && idle < p.config.HealthCheckInterval && idle < p.config.MaxIdleTime {
			p.mu.RLock()
			stillCurrent := p.connections[serverName] == conn
			conn.mu.Lock()
			stillHealthy := conn.isHealthy && time.Since(conn.lastUsed) < p.config.MaxIdleTime
			if stillCurrent && stillHealthy {
				conn.lastUsed = time.Now()
			}
			conn.mu.Unlock()
			p.mu.RUnlock()
			if stillCurrent && stillHealthy {
				if p.debugLogger != nil && p.debugLogger.IsDebugEnabled() {
					p.debugLogger.LogDebug(fmt.Sprintf("[POOL] Reusing healthy connection for %s", serverName))
				}
				return conn, nil
			}
			// Connection changed state concurrently; fall through to the slow path.
		} else if healthy && idle < p.config.MaxIdleTime {
			// Connection is healthy but has been idle past HealthCheckInterval:
			// probe it outside p.mu so other servers are not blocked.
			if p.performHealthCheck(ctx, conn) {
				// Re-verify under p.mu and conn.mu that another caller has not
				// marked conn unhealthy or replaced it while our probe ran.
				p.mu.RLock()
				stillCurrent := p.connections[serverName] == conn
				conn.mu.Lock()
				stillHealthy := conn.isHealthy
				if stillCurrent && stillHealthy {
					conn.lastUsed = time.Now()
				}
				conn.mu.Unlock()
				p.mu.RUnlock()
				if stillCurrent && stillHealthy {
					if p.debugLogger != nil && p.debugLogger.IsDebugEnabled() {
						p.debugLogger.LogDebug(fmt.Sprintf("[POOL] Reusing healthy connection for %s", serverName))
					}
					return conn, nil
				}
				// Fall through to the slow path to pick up or create a replacement.
			} else {
				if p.debugLogger != nil && p.debugLogger.IsDebugEnabled() {
					p.debugLogger.LogDebug(fmt.Sprintf("[POOL] Connection %s failed health check, removing", serverName))
				}
				p.mu.Lock()
				if cur, ok := p.connections[serverName]; ok && cur == conn {
					_ = conn.client.Close()
					delete(p.connections, serverName)
				}
				p.mu.Unlock()
			}
		} else {
			if p.debugLogger != nil && p.debugLogger.IsDebugEnabled() {
				p.debugLogger.LogDebug(fmt.Sprintf("[POOL] Connection %s unhealthy, removing", serverName))
			}
			p.mu.Lock()
			if cur, ok := p.connections[serverName]; ok && cur == conn {
				// Re-check health and idle time under p.mu: another caller may
				// have just probed and refreshed conn before we took the lock.
				conn.mu.RLock()
				stale := !conn.isHealthy || time.Since(conn.lastUsed) >= p.config.MaxIdleTime
				conn.mu.RUnlock()
				if stale {
					_ = conn.client.Close()
					delete(p.connections, serverName)
				}
			}
			p.mu.Unlock()
		}
	}

	// Slow path: create a new connection under write lock, re-checking in case
	// a concurrent caller already replaced it.
	p.mu.Lock()
	defer p.mu.Unlock()

	if existing, ok := p.connections[serverName]; ok {
		existing.mu.RLock()
		isHealthy := existing.isHealthy && time.Since(existing.lastUsed) < p.config.MaxIdleTime
		existing.mu.RUnlock()
		if isHealthy {
			existing.mu.Lock()
			existing.lastUsed = time.Now()
			existing.mu.Unlock()
			return existing, nil
		}
		_ = existing.client.Close()
		delete(p.connections, serverName)
	}

	if p.debugLogger != nil && p.debugLogger.IsDebugEnabled() {
		p.debugLogger.LogDebug(fmt.Sprintf("[POOL] Creating new connection for %s", serverName))
	}
	newConn, err := p.createConnection(ctx, serverName, serverConfig)
	if err != nil {
		return nil, fmt.Errorf("failed to create connection for %s: %w", serverName, err)
	}

	p.connections[serverName] = newConn
	return newConn, nil
}

// performHealthCheck performs a quick health check on the connection
func (p *MCPConnectionPool) performHealthCheck(ctx context.Context, conn *MCPConnection) bool {
	// Create a short timeout context for health check
	healthCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	// Try to list tools as a health check - this is a lightweight operation
	var err error
	if conn.skillsOnly() {
		err = conn.client.Ping(healthCtx)
	} else {
		_, err = conn.client.ListTools(healthCtx, mcp.ListToolsRequest{})
	}
	if err != nil {
		if p.debugLogger != nil && p.debugLogger.IsDebugEnabled() {
			p.debugLogger.LogDebug(fmt.Sprintf("[HEALTH_CHECK] Connection %s failed health check: %v", conn.serverName, err))
		}
		conn.mu.Lock()
		conn.isHealthy = false
		conn.errorCount++
		conn.lastError = err
		conn.mu.Unlock()
		return false
	}

	// Reset error count on successful health check
	conn.mu.Lock()
	conn.errorCount = 0
	conn.lastError = nil
	conn.mu.Unlock()

	return true
}

// createConnection creates a new connection
func (p *MCPConnectionPool) createConnection(ctx context.Context, serverName string, serverConfig config.MCPServerConfig) (*MCPConnection, error) {
	oauthEnabled := p.oauthFlow != nil && !serverConfig.NoOAuth

	mcpClient, err := p.createMCPClient(ctx, serverName, serverConfig)
	if err != nil {
		// SSE transport can return OAuth error during Start()
		if oauthEnabled && IsOAuthError(err) {
			if flowErr := p.oauthFlow.RunAuthFlow(ctx, serverName, err); flowErr != nil {
				return nil, fmt.Errorf("OAuth authorization failed: %w", flowErr)
			}
			// Retry after successful auth
			mcpClient, err = p.createMCPClient(ctx, serverName, serverConfig)
			if err != nil {
				return nil, err
			}
		} else {
			return nil, err
		}
	}

	conn := &MCPConnection{serverConfig: serverConfig}

	if err := p.initializeClient(ctx, mcpClient, conn); err != nil {
		// Streamable HTTP transport returns OAuth error during Initialize()
		if oauthEnabled && IsOAuthError(err) {
			if flowErr := p.oauthFlow.RunAuthFlow(ctx, serverName, err); flowErr != nil {
				_ = mcpClient.Close()
				return nil, fmt.Errorf("OAuth authorization failed: %w", flowErr)
			}
			// Retry initialization after successful auth
			if err := p.initializeClient(ctx, mcpClient, conn); err != nil {
				_ = mcpClient.Close()
				return nil, err
			}
		} else {
			_ = mcpClient.Close()
			return nil, err
		}
	}

	conn.client = mcpClient
	conn.serverName = serverName
	conn.lastUsed = time.Now()
	conn.isHealthy = true

	if p.debugLogger != nil && p.debugLogger.IsDebugEnabled() {
		p.debugLogger.LogDebug(fmt.Sprintf("[POOL] Created connection for %s", serverName))
	}
	return conn, nil
}

// createMCPClient creates an MCP client
func (p *MCPConnectionPool) createMCPClient(ctx context.Context, serverName string, serverConfig config.MCPServerConfig) (client.MCPClient, error) {
	transportType := serverConfig.GetTransportType()

	switch transportType {
	case "stdio":
		return p.createStdioClient(ctx, serverConfig)
	case "sse":
		return p.createSSEClient(ctx, serverConfig)
	case "streamable":
		return p.createStreamableClient(ctx, serverConfig)
	case "inprocess":
		return p.createInProcessClient(serverConfig)
	default:
		return nil, fmt.Errorf("unsupported transport type '%s' for server %s", transportType, serverName)
	}
}

// createStdioClient creates a STDIO client
func (p *MCPConnectionPool) createStdioClient(ctx context.Context, serverConfig config.MCPServerConfig) (client.MCPClient, error) {
	var env []string
	var command string
	var args []string

	if len(serverConfig.Command) > 0 {
		command = serverConfig.Command[0]
		if len(serverConfig.Command) > 1 {
			args = serverConfig.Command[1:]
		} else if len(serverConfig.Args) > 0 {
			args = serverConfig.Args
		}
	}

	if serverConfig.Environment != nil {
		for k, v := range serverConfig.Environment {
			env = append(env, fmt.Sprintf("%s=%s", k, v))
		}
	}

	stdioTransport := transport.NewStdio(command, env, args...)
	stdioClient := client.NewClient(stdioTransport)

	if err := stdioTransport.Start(ctx); err != nil {
		return nil, fmt.Errorf("failed to start stdio transport: %v", err)
	}

	time.Sleep(100 * time.Millisecond)
	return stdioClient, nil
}

// parseHeaders parses "Key: Value" header strings into a map.
func parseHeaders(raw []string) map[string]string {
	if len(raw) == 0 {
		return nil
	}
	headers := make(map[string]string)
	for _, header := range raw {
		parts := strings.SplitN(header, ":", 2)
		if len(parts) == 2 {
			key := strings.TrimSpace(parts[0])
			value := strings.TrimSpace(parts[1])
			headers[key] = value
		}
	}
	if len(headers) == 0 {
		return nil
	}
	return headers
}

// buildOAuthConfig constructs a transport.OAuthConfig from the server config
// and the pool's OAuth flow. Returns nil if OAuth is not applicable.
func (p *MCPConnectionPool) buildOAuthConfig(serverConfig config.MCPServerConfig) (*transport.OAuthConfig, error) {
	if p.oauthFlow == nil || serverConfig.NoOAuth {
		return nil, nil
	}
	tokenStore, err := p.createTokenStore(serverConfig.URL)
	if err != nil {
		return nil, fmt.Errorf("failed to create token store: %w", err)
	}
	cfg := &transport.OAuthConfig{
		HTTPClient:  httpclient.WithUserAgent(&http.Client{Timeout: 30 * time.Second}, p.config.UserAgent),
		RedirectURI: p.oauthFlow.handler.RedirectURI(),
		PKCEEnabled: true,
		TokenStore:  tokenStore,
	}
	if serverConfig.OAuthClientID != "" {
		cfg.ClientID = serverConfig.OAuthClientID
	}
	if serverConfig.OAuthClientSecret != "" {
		cfg.ClientSecret = serverConfig.OAuthClientSecret
	}
	if len(serverConfig.OAuthScopes) > 0 {
		cfg.Scopes = serverConfig.OAuthScopes
	}
	return cfg, nil
}

func (p *MCPConnectionPool) createSSEClient(ctx context.Context, serverConfig config.MCPServerConfig) (client.MCPClient, error) {
	options := []transport.ClientOption{transport.WithHTTPClient(httpclient.WithUserAgent(nil, p.config.UserAgent))}

	if headers := parseHeaders(serverConfig.Headers); headers != nil {
		options = append(options, transport.WithHeaders(headers))
	}

	// Enable OAuth for remote transports when an auth handler is configured
	// and the server hasn't opted out via NoOAuth. Public MCP servers (e.g.
	// PubMed) set NoOAuth to skip dynamic client registration and token
	// exchange, which would otherwise fail with a 404.
	oauthCfg, err := p.buildOAuthConfig(serverConfig)
	if err != nil {
		return nil, err
	}
	if oauthCfg != nil {
		options = append(options, transport.WithOAuth(*oauthCfg))
	}

	sseClient, err := client.NewSSEMCPClient(serverConfig.URL, options...)
	if err != nil {
		return nil, err
	}

	if err := sseClient.Start(ctx); err != nil {
		return nil, fmt.Errorf("failed to start SSE client: %w", err)
	}

	return sseClient, nil
}

// createStreamableClient creates a Streamable client
func (p *MCPConnectionPool) createStreamableClient(ctx context.Context, serverConfig config.MCPServerConfig) (client.MCPClient, error) {
	options := []transport.StreamableHTTPCOption{transport.WithHTTPBasicClient(httpclient.WithUserAgent(nil, p.config.UserAgent))}

	if headers := parseHeaders(serverConfig.Headers); headers != nil {
		options = append(options, transport.WithHTTPHeaders(headers))
	}

	// Enable OAuth for remote transports when an auth handler is configured
	// and the server hasn't opted out via NoOAuth.
	oauthCfg, err := p.buildOAuthConfig(serverConfig)
	if err != nil {
		return nil, err
	}
	if oauthCfg != nil {
		options = append(options, transport.WithHTTPOAuth(*oauthCfg))
	}

	streamableClient, err := client.NewStreamableHttpClient(serverConfig.URL, options...)
	if err != nil {
		return nil, err
	}

	if err := streamableClient.Start(ctx); err != nil {
		return nil, fmt.Errorf("failed to start streamable HTTP client: %w", err)
	}

	return streamableClient, nil
}

// createInProcessClient creates an in-process MCP client that communicates
// directly with an *server.MCPServer in the same process. No subprocess is
// spawned and no network I/O occurs — calls go through JSON marshal →
// MCPServer.HandleMessage → JSON unmarshal, all in-memory.
func (p *MCPConnectionPool) createInProcessClient(serverConfig config.MCPServerConfig) (client.MCPClient, error) {
	srv, ok := serverConfig.InProcessServer.(*server.MCPServer)
	if !ok {
		return nil, fmt.Errorf("InProcessServer must be *server.MCPServer, got %T", serverConfig.InProcessServer)
	}
	inProcessClient, err := client.NewInProcessClient(srv)
	if err != nil {
		return nil, fmt.Errorf("failed to create in-process client: %w", err)
	}
	return inProcessClient, nil
}

// createTokenStore creates a token store for the given server URL.
// If a custom TokenStoreFactory is configured, it is used; otherwise the
// default file-backed token store is created.
func (p *MCPConnectionPool) createTokenStore(serverURL string) (transport.TokenStore, error) {
	if p.tokenStoreFactory != nil {
		return p.tokenStoreFactory(serverURL)
	}
	return NewFileTokenStore(serverURL)
}

// initializeClient initializes the client and captures the server's
// initialize result on the supplied connection so callers can later
// inspect advertised capabilities (e.g. task support).
func (p *MCPConnectionPool) initializeClient(ctx context.Context, c client.MCPClient, conn *MCPConnection) error {
	initCtx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()

	initRequest := mcp.InitializeRequest{}
	initRequest.Params.ProtocolVersion = mcp.LATEST_PROTOCOL_VERSION
	initRequest.Params.ClientInfo = mcp.Implementation{
		Name:    "kit",
		Version: "1.0.0",
	}
	// Advertise task support so servers may return CreateTaskResult for
	// long-running tools/call requests instead of blocking the connection
	// until completion. The client is responsible for polling tasks/get and
	// tasks/result until the task reaches a terminal state.
	initRequest.Params.Capabilities = mcp.ClientCapabilities{
		Tasks: mcp.NewTasksCapability(),
	}

	if conn != nil && !conn.serverConfig.DisableSkills {
		initRequest.Params.Capabilities.Extensions = map[string]any{mcp.ExtensionSkills: map[string]any{}}
	}
	initResult, err := c.Initialize(initCtx, initRequest)
	if err != nil {
		return fmt.Errorf("initialization timeout or failed: %w", err)
	}
	if conn != nil {
		conn.initResult = initResult
	}

	if p.debugLogger != nil && p.debugLogger.IsDebugEnabled() {
		p.debugLogger.LogDebug("[POOL] Initialized MCP client")
	}
	return nil
}

// startHealthCheck starts the health check routine
func (p *MCPConnectionPool) startHealthCheck() {
	ticker := time.NewTicker(p.config.HealthCheckInterval)
	defer ticker.Stop()

	for {
		select {
		case <-p.ctx.Done():
			return
		case <-ticker.C:
			p.checkConnectionsHealth()
		}
	}
}

// checkConnectionsHealth checks the health of all connections
func (p *MCPConnectionPool) checkConnectionsHealth() {
	p.mu.RLock()
	connections := make(map[string]*MCPConnection)
	maps.Copy(connections, p.connections)
	p.mu.RUnlock()

	for serverName, conn := range connections {
		conn.mu.Lock()

		if time.Since(conn.lastUsed) > p.config.MaxIdleTime {
			conn.isHealthy = false
			if p.debugLogger != nil && p.debugLogger.IsDebugEnabled() {
				p.debugLogger.LogDebug(fmt.Sprintf("[HEALTH_CHECK] Connection %s marked as unhealthy due to inactivity", serverName))
			}
		}

		if conn.errorCount > p.config.MaxErrorCount {
			conn.isHealthy = false
			if p.debugLogger != nil && p.debugLogger.IsDebugEnabled() {
				p.debugLogger.LogDebug(fmt.Sprintf("[HEALTH_CHECK] Connection %s marked as unhealthy due to errors", serverName))
			}
		}

		conn.mu.Unlock()
	}
}

// HandleConnectionError records and handles errors for a specific connection.
// It increments the error count and may mark the connection as unhealthy based on
// the error type and configured thresholds. Connection errors (network, transport, 404)
// immediately mark the connection as unhealthy for removal on next access.
// Thread-safe for concurrent error reporting.
func (p *MCPConnectionPool) HandleConnectionError(serverName string, err error) {
	p.mu.RLock()
	conn, exists := p.connections[serverName]
	p.mu.RUnlock()

	if !exists {
		return
	}

	conn.mu.Lock()
	defer conn.mu.Unlock()

	conn.errorCount++
	conn.lastError = err

	if isConnectionError(err) {
		conn.isHealthy = false
		if p.debugLogger != nil && p.debugLogger.IsDebugEnabled() {
			p.debugLogger.LogDebug(fmt.Sprintf("[POOL] Connection %s unhealthy, removing", serverName))
		}

		if strings.Contains(err.Error(), "404") {
			if p.debugLogger != nil && p.debugLogger.IsDebugEnabled() {
				p.debugLogger.LogDebug(fmt.Sprintf("[POOL] 404 error for %s, will recreate on next request", serverName))
			}
		}
	}
}

// ServerName returns the server name associated with this MCP connection.
// This is the configured name from the KIT configuration, not necessarily
// the actual server implementation name.
func (c *MCPConnection) ServerName() string {
	return c.serverName
}

// InitializeResult returns the result captured from the server's initialize
// response, or nil if the connection was created before initialize completed.
// Callers can inspect ServerCapabilities.Tasks to discover task-related
// capability advertisements.
func (c *MCPConnection) InitializeResult() *mcp.InitializeResult {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.initResult
}

// SupportsToolTasks reports whether the server advertised support for
// task-augmented tools/call requests. Returns false when the connection has
// not yet completed initialization or when the server omitted task
// capabilities.
func (c *MCPConnection) SupportsToolTasks() bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return supportsToolTasksFromInit(c.initResult)
}

// supportsToolTasksFromInit reports whether the supplied InitializeResult
// advertises task-augmented tools/call support. Extracted to a free function
// for unit testing without standing up a connection.
func supportsToolTasksFromInit(init *mcp.InitializeResult) bool {
	if init == nil || init.Capabilities.Tasks == nil {
		return false
	}
	req := init.Capabilities.Tasks.Requests
	if req == nil || req.Tools == nil {
		return false
	}
	return req.Tools.Call != nil
}

// ServerSupportsToolTasks reports whether the named server's connection
// advertises task-augmented tools/call support. Returns false when no
// connection exists for the server or when the server didn't advertise the
// capability.
func (p *MCPConnectionPool) ServerSupportsToolTasks(serverName string) bool {
	p.mu.RLock()
	conn, ok := p.connections[serverName]
	p.mu.RUnlock()
	if !ok {
		return false
	}
	return conn.SupportsToolTasks()
}

// GetClients returns a map of all MCP clients currently in the pool.
// The map keys are server names and values are the corresponding MCP client instances.
// The returned map is a copy and modifications won't affect the pool.
// Note that clients may be unhealthy.
func (p *MCPConnectionPool) GetClients() map[string]client.MCPClient {
	p.mu.RLock()
	defer p.mu.RUnlock()

	clients := make(map[string]client.MCPClient)
	for name, conn := range p.connections {
		clients[name] = conn.client
	}
	return clients
}

// HasConnection reports membership, including unhealthy connections, without
// checking health or creating a client.
func (p *MCPConnectionPool) HasConnection(serverName string) bool {
	p.mu.RLock()
	defer p.mu.RUnlock()
	_, exists := p.connections[serverName]
	return exists
}

// RemoveConnection closes and removes a single connection from the pool.
// Returns an error if the connection does not exist or if closing fails.
// Thread-safe for concurrent use.
func (p *MCPConnectionPool) RemoveConnection(serverName string) error {
	p.mu.Lock()
	defer p.mu.Unlock()

	conn, exists := p.connections[serverName]
	if !exists {
		return fmt.Errorf("connection %q not found in pool", serverName)
	}

	err := conn.client.Close()
	delete(p.connections, serverName)

	if p.debugLogger != nil && p.debugLogger.IsDebugEnabled() {
		p.debugLogger.LogDebug(fmt.Sprintf("[POOL] Removed connection %s", serverName))
	}
	return err
}

// Close gracefully shuts down the connection pool, closing all client connections
// and stopping the background health check goroutine. It attempts to close all
// connections even if some fail, logging any errors encountered.
// Safe to call multiple times; subsequent calls are no-ops.
// Always call Close when done with the pool to prevent resource leaks.
func (p *MCPConnectionPool) Close() error {
	p.cancel()

	p.mu.Lock()
	defer p.mu.Unlock()

	for name, conn := range p.connections {
		if err := conn.client.Close(); err != nil {
			if p.debugLogger != nil && p.debugLogger.IsDebugEnabled() {
				p.debugLogger.LogDebug(fmt.Sprintf("[POOL] Failed to close connection %s: %v", name, err))
			}
		}
	}

	if p.debugLogger != nil && p.debugLogger.IsDebugEnabled() {
		p.debugLogger.LogDebug("[POOL] Connection pool closed")
	}
	return nil
}

// isConnectionError checks if the error is connection-related
func isConnectionError(err error) bool {
	if IsOAuthError(err) {
		return false // OAuth errors are recoverable, not connection failures
	}
	errStr := err.Error()
	return strings.Contains(errStr, "Connection not found") ||
		strings.Contains(errStr, "transport error") ||
		strings.Contains(errStr, "request failed with status 404") ||
		strings.Contains(errStr, "connection refused") ||
		strings.Contains(errStr, "no such host") ||
		strings.Contains(errStr, "Client.Timeout exceeded")
}
