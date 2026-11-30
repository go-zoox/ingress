package waf

import (
	"net"
	"net/http"
	"strings"

	"github.com/go-zoox/ingress/core/peerip"
	"github.com/go-zoox/logger"
)

// Result reports the outcome of the WAF check for one request.
type Result struct {
	// Blocked is true when the request must be terminated with the WAF response.
	Blocked bool
	// IPAllowBypass is true when the IP allow gate would have blocked the
	// request but an allow_bypass_paths match let it through.
	IPAllowBypass bool
}

// CheckRequest returns whether the proxy middleware should terminate with the WAF block response.
// If reportFn is non-nil, it is called for each block/audit hit with the action, rule/phase, and client IP.
func CheckRequest(p *Profile, r *http.Request, hostname, path, method string, reportFn func(action string, rule string, cliIP string)) bool {
	return CheckRequestWithMeta(p, r, hostname, path, method, reportFn).Blocked
}

// CheckRequestWithMeta is CheckRequest plus metadata for access logging.
func CheckRequestWithMeta(p *Profile, r *http.Request, hostname, path, method string, reportFn func(action string, rule string, cliIP string)) Result {
	var res Result
	if p == nil || !p.Enabled || r == nil {
		return res
	}

	if hostMatchesAllowList(hostname, p.allowHosts) {
		return res
	}

	cli := clientIP(r, p.TrustProxy, p.XFFIndex, p.trustedNets)

	if len(p.denyNet) > 0 && ipMatchesNets(cli, p.denyNet) {
		stop := !p.GlobalLogOnly
		logHit(stop, "ip deny", hostname, path, method, cli, reportFn)
		res.Blocked = stop
		return res
	}

	if len(p.allowNet) > 0 && !ipMatchesNets(cli, p.allowNet) {
		if p.matchesAllowBypassPath(path) {
			res.IPAllowBypass = true
		} else {
			stop := !p.GlobalLogOnly
			logHit(stop, "ip allow", hostname, path, method, cli, reportFn)
			res.Blocked = stop
			return res
		}
	}

	rawQuery := r.URL.RawQuery
	for _, sr := range p.signatureRules {
		if hostMatchesAllowList(hostname, sr.skipHosts) {
			continue
		}
		if !matchesSignature(sr, r, path, rawQuery) {
			continue
		}
		act := resolveSigAction(sr, p.GlobalLogOnly)
		switch act {
		case ActionPass:
			logHitWithAction(ActionPass, "sig "+sr.id, hostname, path, method, cli, reportFn)
			return res
		case ActionAudit:
			logHitWithAction(ActionAudit, "sig "+sr.id, hostname, path, method, cli, reportFn)
			continue
		default:
			logHitWithAction(ActionBlock, "sig "+sr.id, hostname, path, method, cli, reportFn)
			res.Blocked = true
			return res
		}
	}
	return res
}

// matchesAllowBypassPath reports whether path is canonical and matches one of
// the configured allow_bypass_paths regexps. Non-canonical paths never bypass:
// an upstream that normalizes them could otherwise expose a protected path.
func (p *Profile) matchesAllowBypassPath(path string) bool {
	if p == nil || len(p.bypassAllow) == 0 {
		return false
	}
	if !isCanonicalRequestPath(path) {
		return false
	}
	for _, re := range p.bypassAllow {
		if re != nil && re.MatchString(path) {
			return true
		}
	}
	return false
}

// isCanonicalRequestPath is a deliberately conservative check. Paths carrying
// dot segments, doubled or back slashes, NUL, or encoded separators are never
// exempt from the IP allowlist, because upstream normalization may turn them
// into a protected path.
func isCanonicalRequestPath(path string) bool {
	if path == "" || path[0] != '/' {
		return false
	}
	if strings.ContainsAny(path, "\\\x00") {
		return false
	}
	if strings.Contains(path, "//") {
		return false
	}
	lower := strings.ToLower(path)
	for _, enc := range []string{"%2e", "%2f", "%5c"} {
		if strings.Contains(lower, enc) {
			return false
		}
	}
	trimmed := strings.TrimSuffix(path, "/")
	if trimmed == "" {
		return true
	}
	for _, seg := range strings.Split(trimmed, "/") {
		if seg == "." || seg == ".." {
			return false
		}
	}
	return true
}

func logHit(stop bool, phase, hostname, path, method string, cli net.IP, reportFn func(action string, rule string, cliIP string)) {
	action := ActionAudit
	if stop {
		action = ActionBlock
	}
	logHitWithAction(action, phase, hostname, path, method, cli, reportFn)
}

func logHitWithAction(action, phase, hostname, path, method string, cli net.IP, reportFn func(action string, rule string, cliIP string)) {
	ipStr := "-"
	if cli != nil {
		ipStr = cli.String()
	}
	tag := "[waf audit]"
	switch action {
	case ActionBlock:
		tag = "[waf block]"
	case ActionPass:
		tag = "[waf pass]"
	}
	logger.Warnf("%s phase=%s client_ip=%s host=%s method=%s path=%s", tag, phase, ipStr, hostname, method, path)
	if reportFn != nil {
		reportFn(action, phase, ipStr)
	}
}

func matchesSignature(sr *sigRule, req *http.Request, pathOnly, rawQuery string) bool {
	hdrBuf := ""
	hdrBufFilled := false

	for ti, tk := range sr.targets {
		var blob string
		switch tk {
		case tkPath:
			blob = pathOnly
		case tkQuery:
			blob = rawQuery
		case tkURI:
			if rawQuery == "" {
				blob = pathOnly
			} else {
				blob = pathOnly + "?" + rawQuery
			}
		case tkHeaders:
			if !hdrBufFilled {
				hdrBuf = concatHeaders(req)
				hdrBufFilled = true
			}
			blob = hdrBuf
		case tkHeader:
			name := ""
			if ti < len(sr.hdrNames) {
				name = sr.hdrNames[ti]
			}
			blob = req.Header.Get(name)
		default:
			continue
		}
		if matchBlob(sr, blob) {
			return true
		}
	}
	return false
}

func concatHeaders(req *http.Request) string {
	if req == nil {
		return ""
	}
	var b strings.Builder
	for k, vv := range req.Header {
		kl := strings.ToLower(strings.TrimSpace(k))
		for _, v := range vv {
			b.WriteString(kl)
			b.WriteByte('=')
			b.WriteString(strings.TrimSpace(v))
			b.WriteByte('\n')
		}
	}
	return b.String()
}

func matchBlob(sr *sigRule, s string) bool {
	if sr.contains {
		return strings.Contains(s, sr.pattern)
	}
	if sr.re == nil {
		return false
	}
	return sr.re.MatchString(s)
}

// clientIP resolves the client address used by the WAF IP phase.
//
// Precedence:
//  1. trustedNets non-empty -> trusted-proxy algorithm: only a request whose
//     TCP peer is a trusted proxy may supply X-Forwarded-For; the client is the
//     rightmost XFF hop that is not itself a trusted proxy.
//  2. trust (legacy trust_proxy) -> X-Forwarded-For[xff_index].
//  3. RemoteAddr only (default, strict).
func clientIP(r *http.Request, trust bool, idx int, trustedNets []*net.IPNet) net.IP {
	if r == nil {
		return nil
	}
	if len(trustedNets) > 0 {
		return clientIPWithTrustedProxies(r, trustedNets)
	}
	if !trust {
		return parsePeerIP(r)
	}

	parts := parseXFFIPs(r.Header.Get(headerXForwardedFor))
	if len(parts) == 0 {
		return parsePeerIP(r)
	}
	i := idx
	if i < 0 {
		i = len(parts) + i
	}
	if i >= 0 && i < len(parts) {
		return parts[i]
	}
	return parsePeerIP(r)
}

// clientIPWithTrustedProxies implements the standard rightmost-untrusted-hop
// algorithm. A forged X-Forwarded-For from an untrusted peer is ignored.
func clientIPWithTrustedProxies(r *http.Request, trustedNets []*net.IPNet) net.IP {
	remote := parsePeerIP(r)
	if remote == nil {
		return nil
	}
	if !ipMatchesNets(remote, trustedNets) {
		return remote
	}
	parts := parseXFFIPs(r.Header.Get(headerXForwardedFor))
	for i := len(parts) - 1; i >= 0; i-- {
		if ipMatchesNets(parts[i], trustedNets) {
			continue
		}
		return parts[i]
	}
	return remote
}

// parsePeerIP returns the real TCP peer captured by ingress. It deliberately
// does not use RemoteAddr alone: zoox's realip middleware rewrites RemoteAddr
// from client-controlled forwarding headers.
func parsePeerIP(r *http.Request) net.IP {
	if r == nil {
		return nil
	}
	if peer := peerip.FromRequest(r); peer != "" {
		return net.ParseIP(peer)
	}
	hostPort := strings.TrimSpace(r.RemoteAddr)
	ipStr := hostPort
	if hop, _, err := net.SplitHostPort(hostPort); err == nil {
		ipStr = hop
	}
	return net.ParseIP(ipStr)
}

func parseXFFIPs(raw string) []net.IP {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	var parts []net.IP
	for _, chunk := range strings.Split(raw, ",") {
		chunk = strings.TrimSpace(strings.Trim(chunk, `"`))
		if chunk == "" {
			continue
		}
		if ip := net.ParseIP(chunk); ip != nil {
			parts = append(parts, ip)
		}
	}
	return parts
}
