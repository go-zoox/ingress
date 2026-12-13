package core

import "sync/atomic"

// ProxyMetrics is a process-level snapshot of upstream failure and retry
// counters. It is exported through the admin metrics API
// (GET /api/v1/metrics/overview, field "proxy_upstream") so a dashboard can
// alert on a flapping upstream/tunnel without parsing access logs.
type ProxyMetrics struct {
	UpstreamErrorTotal        uint64 `json:"upstream_error_total"`
	UpstreamRetryTotal        uint64 `json:"upstream_retry_total"`
	UpstreamRetrySuccessTotal uint64 `json:"upstream_retry_success_total"`
	ConnectionResetTotal      uint64 `json:"upstream_connection_reset_total"`
	ConnectionRefusedTotal    uint64 `json:"upstream_connection_refused_total"`
	BrokenPipeTotal           uint64 `json:"upstream_broken_pipe_total"`
	EOFTotal                  uint64 `json:"upstream_eof_total"`
	TimeoutTotal              uint64 `json:"upstream_timeout_total"`
	DNSNotFoundTotal          uint64 `json:"upstream_dns_not_found_total"`
	DNSErrorTotal             uint64 `json:"upstream_dns_error_total"`
	TLSHandshakeTotal         uint64 `json:"upstream_tls_handshake_total"`
	OtherTotal                uint64 `json:"upstream_other_total"`
}

var proxyMetrics struct {
	upstreamErrorTotal        atomic.Uint64
	upstreamRetryTotal        atomic.Uint64
	upstreamRetrySuccessTotal atomic.Uint64
	connectionResetTotal      atomic.Uint64
	connectionRefusedTotal    atomic.Uint64
	brokenPipeTotal           atomic.Uint64
	eofTotal                  atomic.Uint64
	timeoutTotal              atomic.Uint64
	dnsNotFoundTotal          atomic.Uint64
	dnsErrorTotal             atomic.Uint64
	tlsHandshakeTotal         atomic.Uint64
	otherTotal                atomic.Uint64
}

// GetProxyMetrics returns the current proxy counter snapshot.
func GetProxyMetrics() ProxyMetrics {
	return ProxyMetrics{
		UpstreamErrorTotal:        proxyMetrics.upstreamErrorTotal.Load(),
		UpstreamRetryTotal:        proxyMetrics.upstreamRetryTotal.Load(),
		UpstreamRetrySuccessTotal: proxyMetrics.upstreamRetrySuccessTotal.Load(),
		ConnectionResetTotal:      proxyMetrics.connectionResetTotal.Load(),
		ConnectionRefusedTotal:    proxyMetrics.connectionRefusedTotal.Load(),
		BrokenPipeTotal:           proxyMetrics.brokenPipeTotal.Load(),
		EOFTotal:                  proxyMetrics.eofTotal.Load(),
		TimeoutTotal:              proxyMetrics.timeoutTotal.Load(),
		DNSNotFoundTotal:          proxyMetrics.dnsNotFoundTotal.Load(),
		DNSErrorTotal:             proxyMetrics.dnsErrorTotal.Load(),
		TLSHandshakeTotal:         proxyMetrics.tlsHandshakeTotal.Load(),
		OtherTotal:                proxyMetrics.otherTotal.Load(),
	}
}

func recordProxyUpstreamError(kind string) {
	proxyMetrics.upstreamErrorTotal.Add(1)
	switch kind {
	case "connection_reset":
		proxyMetrics.connectionResetTotal.Add(1)
	case "connection_refused":
		proxyMetrics.connectionRefusedTotal.Add(1)
	case "broken_pipe":
		proxyMetrics.brokenPipeTotal.Add(1)
	case "eof":
		proxyMetrics.eofTotal.Add(1)
	case "timeout":
		proxyMetrics.timeoutTotal.Add(1)
	case "dns_not_found":
		proxyMetrics.dnsNotFoundTotal.Add(1)
	case "dns_error":
		proxyMetrics.dnsErrorTotal.Add(1)
	case "tls_handshake":
		proxyMetrics.tlsHandshakeTotal.Add(1)
	case "upgrade":
		// Upgrades are counted in upstream_error_total only.
	default:
		proxyMetrics.otherTotal.Add(1)
	}
}

func recordProxyRetry(string)  { proxyMetrics.upstreamRetryTotal.Add(1) }
func recordProxyRetrySuccess() { proxyMetrics.upstreamRetrySuccessTotal.Add(1) }
