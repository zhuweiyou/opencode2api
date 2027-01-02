// Package ocproxy is the public embedding API for the ocproxy gateway.
//
// It exists so an independent module can build on top of opencode2api without
// importing its internal packages. The wrapper only exposes the gateway
// surface ocproxy needs: a custom proxy transport factory and an HTTP handler.
package ocproxy

import (
	"context"
	"log/slog"
	"net"
	"net/http"
	"time"

	"opencode2api/internal/config"
	"opencode2api/internal/gateway"
	"opencode2api/internal/httpx"
	"opencode2api/internal/telemetry"
)

// CustomProxyEntry is the synthetic proxy entry used by the embedding
// gateway. The actual transport is supplied through SetProxyTransportFactory.
const CustomProxyEntry = gateway.CustomProxyEntry

// Config is the subset of opencode2api configuration ocproxy needs.
type Config struct {
	Listen            string
	ServerKeys        []string
	UpstreamAnonymous string
	Retry             int
	LogLevel          string

	// WarpEnabled turns on the userspace WARP egress pool for the anonymous
	// free lane. An embedder that only has a fixed proxy subscription
	// exhausts the upstream free quota once per exit and then has no way to
	// rotate; WARP mints fresh exits instead.
	WarpEnabled bool
	// WarpPoolSize is the upper bound on WARP exits. Zero means 2.
	WarpPoolSize int
	// WarpStack selects the tunnel address family; empty means "ipv6".
	WarpStack string
	// WarpSourceIPv6 is the outer IPv6 prefix each exit binds its WireGuard
	// socket to. Rotating it is what gives a replacement exit a new public
	// egress instead of reusing a burnt one.
	WarpSourceIPv6 string
}

// ProxyTransportFactory builds the regular and Bun-shaped clients for the
// synthetic proxy entry. responseHeaderTimeout is the upstream header budget.
type ProxyTransportFactory func(name string, responseHeaderTimeout time.Duration) (*http.Client, *http.Client, error)

// SetProxyTransportFactory installs the factory used for CustomProxyEntry.
func SetProxyTransportFactory(factory ProxyTransportFactory) {
	if factory == nil {
		gateway.SetProxyTransportFactory(nil)
		return
	}
	gateway.SetProxyTransportFactory(func(name string, _ config.PerformanceConfig, timeout time.Duration) (*http.Client, *http.Client, error) {
		return factory(name, timeout)
	})
}

// Gateway wraps the opencode2api gateway runtime.
type Gateway struct {
	inner *gateway.Gateway
}

// New builds a gateway with the anonymous free-model lane enabled and the
// synthetic proxy entry installed.
func New(cfg Config, logger *slog.Logger) (*Gateway, error) {
	if logger == nil {
		logger = slog.Default()
	}
	if cfg.Retry < 1 {
		cfg.Retry = 3
	}
	if cfg.UpstreamAnonymous == "" {
		cfg.UpstreamAnonymous = "https://opencode.ai/inference"
	}
	if cfg.LogLevel == "" {
		cfg.LogLevel = "info"
	}
	warpStack := cfg.WarpStack
	if warpStack == "" {
		warpStack = "ipv6"
	}
	warpPoolSize := cfg.WarpPoolSize
	if warpPoolSize <= 0 {
		warpPoolSize = 2
	}
	ocCfg := config.Config{
		Listen:     cfg.Listen,
		ServerKeys: append([]string(nil), cfg.ServerKeys...),
		Anonymous:  true,
		Warp: config.WarpConfig{
			Enabled:    cfg.WarpEnabled,
			PoolSize:   warpPoolSize,
			Stack:      warpStack,
			SourceIPv6: cfg.WarpSourceIPv6,
		},
		Proxies: []string{CustomProxyEntry},
		Upstream: config.UpstreamConfig{
			Zen:       "https://opencode.ai/zen",
			Go:        "https://opencode.ai/zen/go",
			Anonymous: cfg.UpstreamAnonymous,
		},
		Retry: config.RetryConfig{
			MaxAttempts:             cfg.Retry,
			TimeoutSeconds:          300,
			StreamResumeMaxAttempts: 1,
			StreamResumeTimeout:     60,
		},
		Models: config.ModelsConfig{
			RefreshSeconds: 300,
			Protocols:      map[string]string{},
		},
		Performance: config.PerformanceConfig{
			MaxIdleConns:           2048,
			MaxIdleConnsPerHost:    256,
			MaxConnsPerHost:        0,
			IdleConnTimeoutSeconds: 120,
			ConnectTimeoutSeconds:  30,
			FailureCooldownSeconds: 15,
			MaxAnonymousExits:      1,
			FreeTierBlockSeconds:   1,
		},
		Logging: config.LoggingConfig{
			Level:    cfg.LogLevel,
			RingSize: 2000,
		},
		WebUI:  config.WebUIConfig{Enabled: false},
		Prefer: config.TierZen,
	}
	normalized, err := config.Normalize("", ocCfg)
	if err != nil {
		return nil, err
	}
	inner, err := gateway.New(normalized, logger, telemetry.Monitor(), nil)
	if err != nil {
		return nil, err
	}
	return &Gateway{inner: inner}, nil
}

// DialFunc opens a TCP connection through one proxy node.
type DialFunc func(ctx context.Context, network, address string) (net.Conn, error)

// NewBunRoundTripper builds the Bun-shaped transport used for free-model
// inference. The caller supplies the node dialer; the TLS fingerprint and
// HTTP/1.1 wire format stay inside opencode2api.
func NewBunRoundTripper(dial DialFunc, connectTimeout, responseHeaderTimeout time.Duration) (http.RoundTripper, error) {
	return httpx.NewBunTransport(httpx.BunOptions{
		DialContext:           dial,
		ConnectTimeout:        connectTimeout,
		ResponseHeaderTimeout: responseHeaderTimeout,
		IdleConnTimeout:       120 * time.Second,
		MaxIdleConnsPerHost:   8,
	})
}

// Handler returns the OpenAI/Anthropic-compatible HTTP handler.
func (g *Gateway) Handler() http.Handler { return g.inner.Handler() }

// Start launches pricing metadata, model refresh and proxy health-check loops.
func (g *Gateway) Start(ctx context.Context) {
	g.inner.StartPricingMetadata(ctx)
	g.inner.StartModelRefresh(ctx)
	g.inner.StartProxyHealthChecks(ctx)
}

// AnonymousProbeRequest builds the anonymous free-tier health-probe request
// for model against baseURL: agent-shaped payload, fresh canonical session /
// project identity, Bearer public and the lane's wire path and headers. It
// only builds the request; the caller sends it through the node it probes.
func AnonymousProbeRequest(ctx context.Context, baseURL, model string) (*http.Request, error) {
	return gateway.AnonymousProbeRequest(ctx, baseURL, model)
}
