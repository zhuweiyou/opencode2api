package gateway

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"time"

	"opencode2api/internal/config"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestStartPricingMetadataAllowsFreeModelWithoutFreeName(t *testing.T) {
	const metadata = `{"opencode":{"id":"opencode","api":"https://opencode.ai/inference/openai/v1","npm":"@ai-sdk/openai-compatible","models":{"big-pickle":{"id":"big-pickle","reasoning":true,"tool_call":true,"structured_output":true,"modalities":{"input":["text"],"output":["text"]},"limit":{"context":200000,"input":160000,"output":32000},"cost":{"input":0,"output":0}}}}}`
	transport := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.String() != "https://models.opencode.ai/api.json" {
			return nil, fmt.Errorf("unexpected request %s", r.URL)
		}
		return &http.Response{
			StatusCode: http.StatusOK,
			Header:     http.Header{"Content-Type": []string{"application/json"}},
			Body:       io.NopCloser(strings.NewReader(metadata)),
			Request:    r,
		}, nil
	})
	SetProxyTransportFactory(func(string, config.PerformanceConfig, time.Duration) (*http.Client, *http.Client, error) {
		client := &http.Client{Transport: transport}
		return client, client, nil
	})
	defer SetProxyTransportFactory(nil)

	cfg, err := config.Normalize("", config.Config{
		Listen:     "127.0.0.1:0",
		ServerKeys: []string{"test-key"},
		Anonymous:  true,
		Proxies:    []string{CustomProxyEntry},
		Upstream: config.UpstreamConfig{
			Zen:       "https://opencode.ai/zen",
			Go:        "https://opencode.ai/zen/go",
			Anonymous: "https://opencode.ai/inference",
		},
		Retry: config.RetryConfig{MaxAttempts: 1, TimeoutSeconds: 300},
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
		Logging: config.LoggingConfig{Level: "error", RingSize: 2000},
		Prefer:  config.TierZen,
	})
	if err != nil {
		t.Fatal(err)
	}
	g, err := New(cfg, slog.New(slog.NewTextHandler(io.Discard, nil)), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := g.catalog.Route("big-pickle", false, false, true); err == nil {
		t.Fatal("big-pickle routed before pricing metadata was attached")
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	g.StartPricingMetadata(ctx)
	deadline := time.Now().Add(3 * time.Second)
	for !g.catalog.MetadataSnapshot().Ready {
		if time.Now().After(deadline) {
			t.Fatalf("pricing metadata did not refresh: %+v", g.catalog.MetadataSnapshot())
		}
		time.Sleep(10 * time.Millisecond)
	}
	route, err := g.catalog.Route("big-pickle", false, false, true)
	if err != nil {
		t.Fatalf("Route returned error after pricing metadata loaded: %v", err)
	}
	if !route.Anonymous || route.ID != "big-pickle" {
		t.Fatalf("unexpected route: %+v", route)
	}
}
