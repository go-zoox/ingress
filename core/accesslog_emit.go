package core

import (
	"net/http"
	"time"

	"github.com/go-zoox/zoox"
)

func (c *core) logAccess(ctx *zoox.Context, host, target, method, path, proto string, status int, dur time.Duration, meta accessLogMeta) {
	if ctx == nil {
		return
	}
	line := formatAccessLog(ctx.Request, host, target, method, path, proto, status, dur, meta)
	ctx.Logger.Infof("%s", line)
	if c.accessMetricsCb != nil {
		c.accessMetricsCb.OnAccessMetrics(buildAccessMetricsEvent(ctx.Request, host, target, method, path, status, dur, meta))
	}
}

func buildAccessMetricsEvent(req *http.Request, host, target, method, path string, status int, dur time.Duration, meta accessLogMeta) AccessMetricsEvent {
	upstreamStatus := meta.UpstreamStatus
	if upstreamStatus == 0 {
		upstreamStatus = status
	}
	upstreamDur := meta.UpstreamResponseTime
	if upstreamDur == 0 {
		upstreamDur = dur
	}
	realIP := ""
	if req != nil {
		realIP = req.Header.Get("X-Real-IP")
	}
	if realIP == "" {
		realIP = accessLogClientIP(req)
	}
	return AccessMetricsEvent{
		At:                 time.Now(),
		ClientIP:           accessLogClientIP(req),
		RealIP:             realIP,
		Host:               host,
		Target:             target,
		Method:             method,
		Path:               path,
		Status:             status,
		DurationMs:         float64(dur.Milliseconds()),
		UpstreamStatus:     upstreamStatus,
		UpstreamDurationMs: float64(upstreamDur.Milliseconds()),
		CacheHit:           meta.CacheHit,
		WAFBlock:           meta.WAFBlock,
	}
}

// logUpstreamFailure emits the access log line for a request that failed in the
// upstream stage (go-zoox/proxy OnError), regardless of whether an error page
// could still be rendered. Keeping it here (instead of build.go) keeps the
// upstream_attempt / upstream_error fields on every failure line.
func (c *core) logUpstreamFailure(ctx *zoox.Context, host, target, method, path string, status int, kind string, attempt int, ipAllowBypass, authSkip bool, startedAt time.Time) {
	elapsed := time.Since(startedAt)
	c.logAccess(ctx, host, target, method, path, ctx.Request.Proto, status, elapsed, accessLogMeta{
		IPAllowBypass:          ipAllowBypass,
		AuthSkip:               authSkip,
		UpstreamStatus:         status,
		UpstreamResponseLength: -1,
		UpstreamResponseTime:   elapsed,
		UpstreamAttempt:        attempt,
		UpstreamError:          kind,
	})
}
