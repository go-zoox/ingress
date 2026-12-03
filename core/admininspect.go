package core

import (
	"fmt"
	"strconv"

	"github.com/go-zoox/ingress/core/rule"
	"github.com/go-zoox/ingress/core/service"
	"github.com/go-zoox/ingress/core/waf"
)

// IPAllowlistSummary is the per-route IP allowlist state shown by admin tools.
// It reflects the merged rules[].waf config (global baseline + route patch).
type IPAllowlistSummary struct {
	// Enabled is true when the route runs WAF and has a non-empty allow/deny list.
	Enabled          bool     `json:"enabled"`
	Allow            []string `json:"allow,omitempty"`
	Deny             []string `json:"deny,omitempty"`
	AllowBypassPaths []string `json:"allow_bypass_paths,omitempty"`
	AllowCount       int      `json:"allow_count"`
	DenyCount        int      `json:"deny_count"`
	BypassCount      int      `json:"bypass_count"`
	BlockStatus      int      `json:"block_status"`
}

// RouteRow is a flattened routing entry for admin UIs.
type RouteRow struct {
	ID          int                `json:"id"`
	RuleIndex   int                `json:"rule_index"`
	PathIndex   int                `json:"path_index"`
	Host        string             `json:"host"`
	HostType    string             `json:"host_type"`
	Path        string             `json:"path"`
	PathPattern string             `json:"path_pattern"`
	BackendType string             `json:"backend_type"`
	Target      string             `json:"target"`
	WAF         string             `json:"waf"`
	IPAllowlist IPAllowlistSummary `json:"ip_allowlist"`
	Cache       bool               `json:"cache"`
	Auth        string             `json:"auth"`
	HealthCheck string             `json:"health_check"`
	Maintenance string             `json:"maintenance"`
	Enabled     bool               `json:"enabled"`
}

// MatchPreview is the result of a dry-run host/path match.
type MatchPreview struct {
	Matched     bool               `json:"matched"`
	RuleIndex   int                `json:"rule_index"`
	PathIndex   int                `json:"path_index"`
	Host        string             `json:"host"`
	HostType    string             `json:"host_type"`
	Path        string             `json:"path"`
	BackendType string             `json:"backend_type"`
	Target      string             `json:"target"`
	WAF         string             `json:"waf"`
	IPAllowlist IPAllowlistSummary `json:"ip_allowlist"`
	Auth        string             `json:"auth"`
	HealthCheck string             `json:"health_check"`
	Fallback    bool               `json:"fallback"`
	Maintenance string             `json:"maintenance"`
	Message     string             `json:"message,omitempty"`
}

// PrepareForInspect runs inference and compilation checks used by admin tools.
func PrepareForInspect(cfg *Config) error {
	if cfg == nil {
		return fmt.Errorf("config is nil")
	}
	if err := inferBackendTypes(cfg); err != nil {
		return err
	}
	if _, _, err := waf.CompileIngress(cfg.WAF, cfg.Rules); err != nil {
		return err
	}
	_, err := compileRouterIndex(cfg.Rules, cfg.Fallback)
	return err
}

// ListRouteRows returns display rows for all host-level and path-level backends.
func ListRouteRows(cfg *Config) ([]RouteRow, error) {
	if err := inferBackendTypes(cfg); err != nil {
		return nil, err
	}
	var rows []RouteRow
	id := 1
	for i := range cfg.Rules {
		r := &cfg.Rules[i]
		ht := effectiveHostType(r.HostType, r.Host)
		r.HostType = ht
		ipAllowlist, err := describeIPAllowlist(cfg.WAF, r, i)
		if err != nil {
			return nil, err
		}
		rows = append(rows, routeRowFromBackend(id, i, -1, r, ht, "/", r.Backend, ipAllowlist))
		id++
		for j := range r.Paths {
			p := &r.Paths[j]
			rows = append(rows, routeRowFromBackend(id, i, j, r, ht, p.Path, p.Backend, ipAllowlist))
			id++
		}
	}
	return rows, nil
}

// describeIPAllowlist merges the route WAF patch over the global baseline and
// reports whether a per-route IP allowlist is active.
func describeIPAllowlist(global rule.WAF, r *rule.Rule, ruleIdx int) (IPAllowlistSummary, error) {
	if r == nil {
		return IPAllowlistSummary{}, nil
	}
	merged, err := waf.MergePatch(global, r.WAFPatch, ruleIdx)
	if err != nil {
		return IPAllowlistSummary{}, err
	}
	out := IPAllowlistSummary{
		Allow:            merged.Allow,
		Deny:             merged.Deny,
		AllowBypassPaths: merged.AllowBypassPaths,
		AllowCount:       len(merged.Allow),
		DenyCount:        len(merged.Deny),
		BypassCount:      len(merged.AllowBypassPaths),
		BlockStatus:      int(merged.BlockStatusCode),
	}
	if out.BlockStatus <= 0 {
		out.BlockStatus = 403
	}
	out.Enabled = merged.Enabled && (out.AllowCount > 0 || out.DenyCount > 0)
	return out, nil
}

func routeRowFromBackend(id, ruleIndex, pathIndex int, r *rule.Rule, hostType, path string, b rule.Backend, ipAllowlist IPAllowlistSummary) RouteRow {
	bt := getBackendType(b)
	target := backendTargetSummary(b)
	cache := b.Cache.Enabled
	wafLabel := "inherit"
	if len(r.WAFPatch) > 0 {
		wafLabel = "patched"
	}
	return RouteRow{
		ID:          id,
		RuleIndex:   ruleIndex,
		PathIndex:   pathIndex,
		Host:        r.Host,
		HostType:    hostType,
		Path:        path,
		PathPattern: path,
		BackendType: bt,
		Target:      target,
		WAF:         wafLabel,
		IPAllowlist: ipAllowlist,
		Cache:       cache,
		Auth:        authLabelFromBackend(b),
		HealthCheck: healthCheckLabelFromBackend(b),
		Maintenance: maintenanceLabelFromRule(r),
		Enabled:     r.IsEnabled(),
	}
}

func backendTargetSummary(b rule.Backend) string {
	switch getBackendType(b) {
	case backendTypeRedirect:
		if b.Redirect.URL != "" {
			return b.Redirect.URL
		}
		return "(redirect)"
	case backendTypeHandler:
		if b.Handler.Type != "" {
			return b.Handler.Type
		}
		return "(handler)"
	default:
		s := b.Service
		if s.Name == "" {
			return ""
		}
		port := s.Port
		if port == 0 {
			if s.Protocol == "https" {
				port = 443
			} else {
				port = 80
			}
		}
		return s.Name + ":" + strconv.FormatInt(port, 10)
	}
}

func authLabelFromBackend(b rule.Backend) string {
	if b.Service.Auth.Type == "" {
		return ""
	}
	label := authLabelFromAuthFields(b.Service.Auth)
	if b.Service.Auth.Enabled != nil && !*b.Service.Auth.Enabled {
		label += " (disabled)"
	}
	return label
}

func healthCheckLabelFromBackend(b rule.Backend) string {
	return healthCheckLabelFromService(&b.Service)
}

func authLabelFromService(s *service.Service) string {
	if s == nil || s.Auth.Type == "" {
		return ""
	}
	label := authLabelFromAuthFields(s.Auth)
	if s.Auth.Enabled != nil && !*s.Auth.Enabled {
		label += " (disabled)"
	}
	return label
}

func authLabelFromAuthFields(auth service.Auth) string {
	label := authLabelWithoutExcludes(auth)
	if n := len(auth.ExcludePaths); n > 0 {
		label += fmt.Sprintf(" · 免认证 %d", n)
	}
	return label
}

func authLabelWithoutExcludes(auth service.Auth) string {
	switch auth.Type {
	case "basic":
		cnt := len(auth.Basic.Users)
		return fmt.Sprintf("basic (%d users)", cnt)
	case "bearer":
		return "bearer"
	case "oauth2":
		provider := auth.OAuth2.Provider
		if provider != "" {
			return fmt.Sprintf("oauth2 (%s)", provider)
		}
		return "oauth2"
	default:
		return auth.Type
	}
}

func healthCheckLabelFromService(s *service.Service) string {
	if s == nil {
		return ""
	}
	hc := s.HealthCheck
	if !hc.Enable {
		return ""
	}
	if hc.Ok {
		return "✓(ok)"
	}
	return "✓"
}

// RequestMatchesRoute reports whether requestHost and requestPath are routed to the
// flattened route identified by ruleIndex and pathIndex (-1 = rule-level backend).
func RequestMatchesRoute(cfg *Config, ruleIndex, pathIndex int, requestHost, requestPath string) (bool, error) {
	if cfg == nil || ruleIndex < 0 || ruleIndex >= len(cfg.Rules) {
		return false, nil
	}
	if !cfg.Rules[ruleIndex].IsEnabled() {
		return false, nil
	}
	if err := inferBackendTypes(cfg); err != nil {
		return false, err
	}
	idx, err := compileRouterIndex(cfg.Rules, cfg.Fallback)
	if err != nil {
		return false, err
	}

	hm, err := matchHostIndex(idx, cfg.Rules, cfg.Fallback, requestHost)
	if err != nil {
		if err == ErrHostNotFound {
			return false, nil
		}
		return false, err
	}
	if hm.ruleIndex != ruleIndex {
		return false, nil
	}

	// Rule-level row (path_index -1): all traffic for this host rule.
	if pathIndex < 0 {
		return true, nil
	}

	if !hm.IsPathsExist {
		return false, nil
	}

	_, mp, _, _, perr := matchPathWithRouter(idx, cfg.Rules, ruleIndex, requestPath, requestHost, hm.hostSubmatches)
	if perr == ErrPathNotFound {
		return false, nil
	}
	if perr != nil {
		return false, perr
	}
	if mp == nil {
		return false, nil
	}
	for j := range cfg.Rules[ruleIndex].Paths {
		if &cfg.Rules[ruleIndex].Paths[j] == mp {
			return j == pathIndex, nil
		}
	}
	return false, nil
}

// MatchPathIndexForRule returns the path index within ruleIndex that matches requestPath,
// or -1 when no path matches (rule-level default). Used for per-path traffic breakdown.
func MatchPathIndexForRule(cfg *Config, ruleIndex int, requestHost, requestPath string) (int, error) {
	if cfg == nil || ruleIndex < 0 || ruleIndex >= len(cfg.Rules) {
		return -1, fmt.Errorf("rule index out of range")
	}
	matched, err := RequestMatchesRoute(cfg, ruleIndex, -1, requestHost, requestPath)
	if err != nil || !matched {
		return -1, err
	}
	r := &cfg.Rules[ruleIndex]
	if len(r.Paths) == 0 {
		return -1, nil
	}
	if err := inferBackendTypes(cfg); err != nil {
		return -1, err
	}
	idx, err := compileRouterIndex(cfg.Rules, cfg.Fallback)
	if err != nil {
		return -1, err
	}
	hm, err := matchHostIndex(idx, cfg.Rules, cfg.Fallback, requestHost)
	if err != nil {
		return -1, err
	}
	if hm.ruleIndex != ruleIndex {
		return -1, nil
	}
	_, mp, _, _, perr := matchPathWithRouter(idx, cfg.Rules, ruleIndex, requestPath, requestHost, hm.hostSubmatches)
	if perr == ErrPathNotFound || mp == nil {
		return -1, nil
	}
	if perr != nil {
		return -1, perr
	}
	for j := range r.Paths {
		if &r.Paths[j] == mp {
			return j, nil
		}
	}
	return -1, nil
}

// PreviewMatch dry-runs routing for host and path without starting a server.
func PreviewMatch(cfg *Config, host, path string) (*MatchPreview, error) {
	if err := inferBackendTypes(cfg); err != nil {
		return nil, err
	}
	idx, err := compileRouterIndex(cfg.Rules, cfg.Fallback)
	if err != nil {
		return nil, err
	}

	hm, err := matchHostIndex(idx, cfg.Rules, cfg.Fallback, host)
	if err != nil {
		if err == ErrHostNotFound {
			return &MatchPreview{Matched: false, Message: "no host rule matched"}, nil
		}
		return nil, err
	}

	t := hm.Rule
	bt := getBackendType(t.Backend)
	target := backendTargetSummary(t.Backend)
	matchedPath := "/"
	matchedPathIndex := -1
	var svc *service.Service = hm.Service

	var ipAllowlist IPAllowlistSummary
	if hm.ruleIndex >= 0 {
		ipAllowlist, err = describeIPAllowlist(cfg.WAF, t, hm.ruleIndex)
		if err != nil {
			return nil, err
		}
	}

	if hm.IsPathsExist && hm.ruleIndex >= 0 {
		ps, mp, _, _, perr := matchPathWithRouter(idx, cfg.Rules, hm.ruleIndex, path, host, hm.hostSubmatches)
		if perr != nil {
			if perr == ErrPathNotFound {
				return &MatchPreview{
					Matched:     false,
					RuleIndex:   hm.ruleIndex,
					PathIndex:   -1,
					Host:        t.Host,
					HostType:    t.HostType,
					IPAllowlist: ipAllowlist,
					Message:     "host matched but path did not",
				}, nil
			}
			return nil, perr
		}
		svc = ps
		if mp != nil {
			matchedPath = mp.Path
			bt = getBackendType(mp.Backend)
			target = backendTargetSummary(mp.Backend)
			// locate the path index for precise UI highlighting
			for j := range t.Paths {
				if &t.Paths[j] == mp {
					matchedPathIndex = j
					break
				}
			}
		}
	}

	if hm.ruleIndex < 0 {
		return &MatchPreview{
			Matched:     true,
			RuleIndex:   -1,
			PathIndex:   -1,
			Host:        fallbackRuleHost,
			HostType:    hostTypeExact,
			Path:        matchedPath,
			BackendType: backendTypeService,
			Target:      backendTargetSummary(cfg.Fallback),
			Auth:        authLabelFromBackend(cfg.Fallback),
			HealthCheck: healthCheckLabelFromBackend(cfg.Fallback),
			Fallback:    true,
		}, nil
	}

	if svc != nil {
		target = serviceTarget(svc)
	}

	return &MatchPreview{
		Matched:     true,
		RuleIndex:   hm.ruleIndex,
		PathIndex:   matchedPathIndex,
		Host:        t.Host,
		HostType:    t.HostType,
		Path:        matchedPath,
		BackendType: bt,
		Target:      target,
		WAF:         "inherit",
		IPAllowlist: ipAllowlist,
		Auth:        authLabelFromService(svc),
		HealthCheck: healthCheckLabelFromService(svc),
		Maintenance: maintenanceLabelFromRule(t),
	}, nil
}

// CacheGlobalView describes top-level cache engine settings.
type CacheGlobalView struct {
	Enabled bool   `json:"enabled"`
	Engine  string `json:"engine"`
	TTL     int64  `json:"ttl"`
	Host    string `json:"host"`
	Port    int64  `json:"port"`
	Prefix  string `json:"prefix"`
}

// CacheRouteRow is a route/path with HTTP response cache enabled.
type CacheRouteRow struct {
	ID          int    `json:"id"`
	RuleIndex   int    `json:"rule_index"`
	Host        string `json:"host"`
	Path        string `json:"path"`
	BackendType string `json:"backend_type"`
	Target      string `json:"target"`
	TTL         int64  `json:"ttl"`
	MaxBodyKB   int64  `json:"max_body_kb"`
	KeyHash     string `json:"key_hash"`
}

// CacheGlobalViewFromConfig builds the global cache panel from ingress config.
func CacheGlobalViewFromConfig(cfg *Config) CacheGlobalView {
	if cfg == nil {
		return CacheGlobalView{Engine: "memory"}
	}
	engine := "memory"
	enabled := cfg.Cache.Host != ""
	if enabled {
		engine = "redis"
	}
	ttl := cfg.Cache.TTL
	if ttl == 0 {
		ttl = 60
	}
	prefix := cfg.Cache.Prefix
	if prefix == "" && enabled {
		prefix = "gozoox-ingress:"
	}
	return CacheGlobalView{
		Enabled: enabled || cfg.Cache.Prefix != "",
		Engine:  engine,
		TTL:     ttl,
		Host:    cfg.Cache.Host,
		Port:    cfg.Cache.Port,
		Prefix:  prefix,
	}
}

// ListCacheRouteRows returns backends with backend.cache.enabled.
func ListCacheRouteRows(cfg *Config) ([]CacheRouteRow, error) {
	if err := inferBackendTypes(cfg); err != nil {
		return nil, err
	}
	var rows []CacheRouteRow
	id := 1
	for i := range cfg.Rules {
		r := &cfg.Rules[i]
		if r.Backend.Cache.Enabled {
			rows = append(rows, cacheRowFromBackend(id, i, "/", r.Host, r.Backend))
			id++
		}
		for j := range r.Paths {
			p := &r.Paths[j]
			if p.Backend.Cache.Enabled {
				rows = append(rows, cacheRowFromBackend(id, i, p.Path, r.Host, p.Backend))
				id++
			}
		}
	}
	return rows, nil
}

func cacheRowFromBackend(id, ruleIndex int, path, host string, b rule.Backend) CacheRouteRow {
	c := b.Cache
	ttl := c.TTL
	if ttl == 0 {
		ttl = 300
	}
	maxKB := c.MaxBodyBytes / 1024
	if maxKB == 0 {
		maxKB = 2048
	}
	kh := c.KeyHash
	if kh == "" {
		kh = "md5"
	}
	return CacheRouteRow{
		ID:          id,
		RuleIndex:   ruleIndex,
		Host:        host,
		Path:        path,
		BackendType: getBackendType(b),
		Target:      backendTargetSummary(b),
		TTL:         ttl,
		MaxBodyKB:   maxKB,
		KeyHash:     kh,
	}
}

func serviceTarget(s *service.Service) string {
	if s == nil {
		return ""
	}
	port := s.Port
	if port == 0 {
		if s.Protocol == "https" {
			port = 443
		} else {
			port = 80
		}
	}
	return s.Name + ":" + strconv.FormatInt(port, 10)
}
