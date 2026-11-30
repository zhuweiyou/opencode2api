package gateway

import (
	"net/http"
	"time"

	"opencode2api/internal/config"
)

// CustomProxyEntry is the sentinel proxy entry an embedding gateway can place
// in config.proxies. ValidateProxyEntry accepts it as an ordinary HTTP URL;
// transportPool intercepts it and asks the registered factory for clients.
const CustomProxyEntry = "http://ocproxy-pool.invalid:1"

// ProxyTransportFactory builds the regular and Bun-shaped clients backing a
// synthetic proxy entry. The regular client is used for model discovery and
// other non-free traffic; the Bun client is used for free-model inference.
type ProxyTransportFactory func(name string, cfg config.PerformanceConfig, responseHeaderTimeout time.Duration) (*http.Client, *http.Client, error)

var customProxyTransportFactory ProxyTransportFactory

// SetProxyTransportFactory installs the process-wide factory used for
// CustomProxyEntry. Pass nil to clear it.
func SetProxyTransportFactory(factory ProxyTransportFactory) {
	customProxyTransportFactory = factory
}

func customProxyFactory() ProxyTransportFactory {
	return customProxyTransportFactory
}
