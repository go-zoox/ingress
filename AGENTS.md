# Agent notes (go-zoox/ingress)

Context for humans and coding agents working on this repository.

## Host routing

- **Compile path**: `core/prepare.go` calls `compileRouterIndex` in `core/compile.go` on startup and on config reload. Host and path patterns are compiled once (Go `regexp`); invalid patterns fail startup/reload.
- **`rules[].enabled`**: Optional; default **enabled** when omitted (`rule.IsEnabled()`). Disabled rules are **skipped in the router index** (no host/path match) but remain in `cfg.Rules` for validation, admin list, and WAF/rate-limit index alignment. Admin: Rules table **状态** column + form checkbox; **drag handle** reorder (`RulesEditor`, `useListDragReorder`).
- **`host_type` resolution**: If `host_type` is omitted or set to `auto`, the effective type is chosen from the `host` string at compile time and **written back** to `rule.Rule.HostType`. Downstream code (`core/match.go`, `core/build.go`, service name templates) relies on that final value, not only on the YAML omission.
- **Inference order** (when auto):
  1. If `host` contains regexp metacharacters `( ) [ ] ^ $ | + ? \` → **regex**
  2. Else if `host` contains `*` → **wildcard**
  3. Else → **exact**
- Regex is checked before `*` so patterns like `^.*\.example\.com$` are not misclassified as wildcard.
- **Explicit `host_type: exact`**: Disables inference; `host` is matched as a literal string even if it looks like a pattern (rare).
- **Upstream Host mode**: Prefer **`backend.service.mode`** (`internal` / `external`). Legacy **`backend.mode`** is an alias when `service.mode` is empty; both must not disagree. `internal` (default) keeps the client `Host` unless `service.request.host.rewrite` is set. `external` sets `Host` to the upstream (`service.Host()`). Explicit `request.host.rewrite` wins. Fallback uses `host: @@fallback` (`core/host_rewrite.go`).
- **Path strip prefix**: On **`paths[].backend.service` only**, `strip_prefix: true` expands at load time to `request.path.rewrites` using that path’s `paths[].path` (see `core/strip_prefix.go`). Cannot combine with explicit `request.path.rewrites` on the same backend.
- **Default upstream port**: `backend.service.port` may be omitted (`0`). `core/service/host.go` then uses **443** when `protocol` is **`https`** and **80** when **`http`** (or default/empty). First `Host()` / `Target()` call may write the chosen port back onto the loaded `Service` value.
- **`service.protocol` omission**: Unset or empty defaults to **`http`** (`protocol,default=http` on `core/service.Service` and the same default in `Host()` / `Target()`).

## Forward proxy (`rules[].connect_proxy`)

- **What it handles**: after ingress terminates TLS, both `CONNECT host:port` and absolute-form `GET http://host/...` are forward-proxy requests; their HTTP Host is the destination, so they match by **TLS SNI**, not `ctx.Hostname()`.
- **Routing**: `core/connect_proxy.go` compiles a dedicated connect-only host index. It must not reuse the normal router, otherwise an earlier wildcard/normal rule shadows the connect rule and returns 404. Rule order remains first-match within connect-enabled rules.
- **Upstream**: `connect_proxy.upstream` is a `service.Service` for the next HTTP proxy hop (Anchor `:3128`). If omitted, it falls back to `rules[].backend.service` for backward compatibility; a normal backend can therefore be a different service.
- **ACL**: `allowed_targets` are Go regexes matched against the **complete canonical `host:port`**. CONNECT supplies the authority directly; HTTP absolute-form uses `:80` when the URL has no port. A non-match returns 403. Empty means unrestricted.
- **Auth**: ingress forwards `Proxy-Authorization`; the downstream proxy validates accounts and returns 407. Ingress does not store proxy credentials and the rule's normal `service.auth` is not applied to proxy requests.
- **Limits**: `connect_timeout`, `response_timeout`, `idle_timeout`, and `max_connections` are supported. Global/rule `rate_limit` is applied before dialing. CONNECT hijack happens only after the upstream returns 2xx.
- **Admin UI**: route editor section **正向代理** (`ConnectProxyFormFields.tsx`) serializes `connect_proxy` in `configEntities.ts`; tests: `configEntities.connectProxy.test.ts`. Go tests: `core/connect_proxy_test.go`.
- **HTTP/2**: CONNECT currently requires HTTP/1.1 (`curl -x https` negotiates HTTP/1.1). HTTP/2 CONNECT would require zoox/h2 work and is explicitly rejected with 505.

## Common pitfalls

- **`\w` in Go regex** matches `[0-9A-Za-z_]`, not `-`. Subdomains such as `custom-domain.inlets.example.com` will not match `(\w+).inlets.example.com`; use something like `([a-zA-Z0-9-]+)` or a wildcard host if appropriate.
- **Omitting `host_type` is not “always exact”**: It is “auto”. Plain hostnames (letters, digits, dots, hyphens only, no `*` or regex metacharacters) still resolve to **exact**.

## HTTP/2 and HTTP/3 (zoox)

Ingress runs on [github.com/go-zoox/zoox](https://github.com/go-zoox/zoox). Protocol features are implemented there; ingress **maps YAML → `zoox.Application.Config`** in `core/build.go`.

- **HTTP/2 over TLS**: When `https.port` is set and TLS is available (files or SNI loader), zoox configures the HTTPS server with HTTP/2 (ALPN `h2`). No separate ingress flag.
- **`enable_h2c`**: Cleartext HTTP/2 on the plaintext HTTP listener (`port`). Unsafe on untrusted networks; use only behind a trusted LB or for local testing.
- **HTTP/3**: Under `https:` — `enable_http3`, optional `http3_port` (default same as `https.port`), optional `http3_altsvc_max_age` (`Alt-Svc` `ma=` seconds; `0` uses framework default; negative disables the header). Requires TCP HTTPS and TLS; opens a UDP listener for QUIC.

Zoox may also honor env overrides when unset in config: `ENABLE_H2C`, `ENABLE_HTTP3`, `HTTP3_PORT`, `HTTP3_ALTSVC_MAX_AGE` (see zoox `BuiltInEnv*` in `application.go` / `constants.go`).

## HTTP -> HTTPS redirect behavior

- Global redirect is configured under `https.redirect_from_http` in `core/config.go`.
- **Default behavior**: when `https.port` is set, forced HTTP -> HTTPS redirect is **not** active unless `https.redirect_from_http.enabled: true`.
- `permanent: true` returns 301; `permanent: false` returns 302, unless **`with_origin_method_and_body: true`** uses **308**/**307** instead (**302**/**301** when false).
- `exclude_paths` uses exact path matching and skips forced redirect for matched paths.
- Redirect is decided before route matching in `core/build.go` (`shouldRedirectFromHTTP`), while route-level redirect (`rules[].backend.redirect`) still applies in normal route flow.
- HTTPS detection checks both TLS and `X-Forwarded-Proto: https` to avoid redirect loops behind trusted proxies/LBs.

## Logging (`logging` in ingress.yaml = zoox `Config.Logger`)

- Ingress **`logging`** decodes as **`zcfg.Logger`** and is copied to **`app.Config.Logger`** in `prepare()` when `level` or `transports` is set. Zoox **`Logger()`** builds console + transports (`components/application/logger`).
- Use **`logging.transports`** with `type: file`, `path`, `levels` (same as zoox). No separate ingress-only logging types.
- Relative **`path`** / **`levels.*`** values resolve against the **ingress config file directory** (`core.ResolveConfigPaths` in `run` / `validate`), not the process cwd.

## Access logging

- Access logs use `formatAccessLog` in `core/accesslog.go`, emitted from `core/build.go`.
- Format: `{client_ip} {host} -> {target} "{method} {path} {proto}" {status} {duration_ms} cache_hit=… waf_block=… real_ip=… referer=… ua=… xff=… tls_* upstream_*`.
- WAF blocks, redirects, handler, and upstream proxy share the same line shape.
- `xff=` is the **inbound** `X-Forwarded-For` captured before the upstream hop; with [`request.headers_remove`](#request-header-removal-requestheaders_remove) the upstream may receive a different value — or none.

## Request header removal (`request.headers_remove`)

- **Config**: optional `[]string` on a **service** backend — `rules[].backend.service.request.headers_remove`, `rules[].paths[].backend.service.request.headers_remove`, `fallback.service.request.headers_remove`. Field is `Request.RemoveHeaders` (`config:"headers_remove"`) on `core/service/service.go`; the canonicalised list lands in `Request.RemoveHeadersCompiled` (`config:"-"`).
- **Semantics**: header **names** only (no values), case-insensitive (`http.CanonicalHeaderKey`), deleted from the outbound request as the **very last step** — after `request.headers` is applied, after hop-by-hop cleanup, and after `go-zoox/proxy` synthesises `X-Real-IP` / `X-Forwarded-Proto|Host|Port|Target` and handles `X-Forwarded-For` per `proxy.trust_proxy`. Deleting a missing header is a no-op; hop-by-hop names are allowed but pointless. A path-level `backend.service` **replaces** the rule-level one, so the list must be repeated on the path backend.
- **Why Transport-level**: `Config.OnRequest` / plugin-level deletion cannot work — the proxy re-adds the forwarding headers after `OnRequest`. `core/proxy_strip_headers.go` `stripRequestHeadersTransport` wraps the proxy's `Transport`, clones the request, and `Header.Del`s each name (case-insensitive, inbound request untouched); `core/proxy_retry.go` installs it (`upstream.Transport = newStripRequestHeadersTransport(http.DefaultTransport, remove)`), so every retry attempt strips too. The compiled list rides on the request context (`proxyStripHeadersKey`, `withProxyStripHeaders` in `core/build.go`, `proxyStripHeadersFromRequest` in `proxy_retry.go`) because zoox `ctx.Set` aliases response headers.
- **Compile path**: `core/service/request_headers_remove.go` (`CompileRequestHeadersRemove`, `CompileRequestHeadersRemoveSelf`), `core/request_headers_remove.go` (`compileAllRequestHeadersRemove`), called from `core/prepare.go` after auth exclude paths (errors prefixed `rules[%d].backend.service:` / `rules[%d].paths[%d].backend.service:` / `fallback.service:`). `core/service/validate.go` runs the same validation for `ingress validate` (error location prefix `rules[i] host="…" path="…".service:`). `core/backend_type.go` `servicePopulated` counts a non-empty list, so a backend with only `headers_remove` still infers `type: service`.
- **Validation** (`CompileRequestHeadersRemove`): empty name (`request.headers_remove contains an empty header name`); invalid token (`request.headers_remove: invalid header name "…"`); `Host` (deleting it is rejected — use `request.host.rewrite` or `backend.service.mode: external`); conflict with `request.headers` in the same scope (`… also appears in request.headers; a header cannot be both set and removed in the same scope`); duplicate after canonicalisation (`… duplicate header name "X-Foo" (names are case-insensitive)`).
- **Observed behavior (verified end-to-end)**: ingress' zoox `middleware.RealIP()` adopts client-supplied `True-Client-IP` / `X-Real-IP` / `X-Forwarded-For` as `RemoteAddr` (a bare IP, no port); go-zoox/proxy then cannot `SplitHostPort`, so a parseable inbound `X-Forwarded-For` (including duplicated header lines) is forwarded **as-is** in both trust modes, and `X-Real-IP`-only / `True-Client-IP`-only requests produce **no** `X-Forwarded-For`. `trust_proxy` only controls generation — it does **not** sanitise client-supplied headers; `headers_remove` is the only guarantee. Never describe `trust_proxy` as sanitising.
- **Not applied to** `rules[].connect_proxy` forward-proxy traffic: `core/connect_proxy.go` uses its own `newConnectHTTPProxyTransport` and never the strip transport.
- **Interactions**: `backend.cache` keys/fingerprints are computed from the inbound request before the proxy hop, so a removed header listed in `key_headers` still participates; `compression.upstream_accept_encoding: passthrough` forwards the client `Accept-Encoding` (removing it makes the upstream answer identity so ingress compresses), and `prefer_identity` sets `Accept-Encoding: identity` in `OnRequest` — earlier than the strip — so listing `Accept-Encoding` in `headers_remove` still wins. Access log `xff=` keeps the inbound value.
- **Admin UI**: `core/admin/web/src/components/config/ServiceRequestFormFields.tsx` (editor + presets), `core/admin/web/src/lib/requestHeadersRemove.ts` (`HEADERS_REMOVE_PRESETS`, `applyPreset`, `validateHeadersRemove`), `core/admin/web/src/lib/configEntities.ts` mapping; tests `lib/requestHeadersRemove.test.ts`, `lib/configEntities.headersRemove.test.ts`.
- **Tests/examples/docs**: `core/proxy_strip_headers_test.go`, `core/build_headers_remove_test.go`, `core/validate_headers_remove_test.go`; `examples/headers-remove/`; `docs/guide/rewriting.md`, `docs/zh/guide/rewriting.md`, `docs/guide/configuration.md`, `docs/zh/guide/configuration.md`, `docs/examples/headers-remove.md`, `docs/zh/examples/headers-remove.md`.

## HTTP response cache (`backend.cache`)

- **Where**: `core/build.go` — **service** after auth/DNS (cache hit short-circuits before `go-zoox/proxy`); **handler** wraps `ctx.Writer` with `zooxHTTPCacheCaptureRW` when storing; **redirect** tries cache before `applyRedirect` and stores the final `Location` after expansion (GET only). Validate accepts `cache.enabled` for **service**, **handler**, and **redirect** (`core/validate.go`).
- **Defaults**: off without `cache.enabled: true`. Applied in `normalizeHTTPCache` (`core/http_cache.go`): TTL 300s, max body 2MiB, fingerprint `md5`, methods `GET`+`HEAD`, **no default `key_headers`** (empty = no request headers in the fingerprint; names dedupe **case-insensitively** via `http.CanonicalHeaderKey`), client bypass tokens `no-cache` / `no-store` / `max-age=0`, `Pragma: no-cache` honored by default, skip responses with **`Set-Cookie`** by default (`skip_when_set_cookie`). **`skip_vary`** default false: non-empty origin **`Vary`** ⇒ do not store; when **`skip_vary`**, **`Vary` is omitted** from stored JSON and stripped on hits.
- **Per-path rules (`backend.cache.paths`)**: Optional ordered list; first match wins (`action: cache` or `bypass`). Unmatched paths use **`default`** (`cache` or `bypass`; default `cache`). Per-rule **`ttl`** / **`max_body_bytes`** override backend defaults. Compiled at validate/prepare (`compileBackendCachePathRules`); gate via `httpCachePolicyForRequest` in `core/build.go`. **`match_type: auto`** mirrors host inference (regex metacharacters → regex; trailing `/` → prefix; else exact).
- **POST + JSON cache keys**: On a path rule, `methods: [POST]` and `key_json: [dot.paths]` (e.g. `product.id`) fingerprint selected JSON fields; request body is cloned and replayed to upstream (`readAndReplayRequestBody`). Global `cache.methods` must not include POST. Keys use prefix **`httpcache:v2:`** when `key_json` is set; missing fields / non-JSON / `{}` skip cache. Example: `examples/advanced/http-response-cache-post-json.yaml`.
- **Upstream Host mode**: Prefer **`backend.service.mode`** (`internal` / `external`); **`backend.mode`** is a legacy alias. Both may not be set to different values. See `effectiveBackendMode` / `effectiveHostRewrite` (`core/host_rewrite.go`).
- **Keys**: prefix `httpcache:v1:` (under the global `cache.prefix` when using Redis). Canonical string treats **HEAD method as GET** for fingerprinting so both can share an entry.
- **Store**: **GET** only for population: proxy upstream in `OnResponse`; handler after executing handler; redirect after final URL is known. Handler uses an optional body capture buffer; other methods may still **hit** cache (e.g. HEAD shares GET key).
- **Logs**: hits append `cache_hit=1` to the access log line (service proxy, handler, and redirect).
- **Hit header**: cache hits send **`X-Ingress-Cache: hit`** by default (`backend.cache.response_header` to customize name/value).

Separate from matcher KV: top-level `cache` still configures the shared `ctx.Cache()` backend (`core/prepare.go`, `core/match.go` uses `match.host:v2:` keys).

## Static asset compression (`compression`)

- **Config**: `compression` global / `rules[].compression` / `rules[].paths[].compression`. Merge order **global → rule → path**; each layer only overrides fields it sets explicitly (`levels` merges per coding, `exclude_paths` appends to the inherited list, `algorithms`/`static_extensions`/`mime_types` replace), and local `enabled: false` turns it off for that scope. Default **off** (`enabled: false`; a missing block = feature off). Compiled in `core/compression/` at prepare time and reused by `ingress validate` (`compression.Compile`). `exclude_paths` entries are scalar-or-`{match, match_type}` (`auto` / `exact` / `prefix` / `regexp`, same `auto` inference as `auth.exclude_paths`); scalar entries are normalized to `{match: …}` in `core.LoadConfigFile` for global/rule/path (same `go-zoox/tag` workaround). `static_extensions` and `levels` are pointer-typed: `*[]string` (nil = built-in list, non-nil empty = **no suffix gate**, non-nil = custom list) because `go-zoox/tag` decodes an empty YAML list to nil, and `CompressionLevels` (not `map[string]int`, which panics in that decoder) with per-coding `*int` inheritance.
- **Gates**: request = GET only (HEAD skipped), path suffix in `static_extensions`, path not in `exclude_paths`. Response = status 200, no upstream `Content-Encoding` (empty/`identity` counts as uncompressed), compressible `Content-Type` (built-in allowlist + `mime_types`, minus already-compressed/binary types), no `Cache-Control: no-transform`, skip `Range`/206/304/204/101/SSE, known `Content-Length` within `[min_size, max_size]`.
- **Negotiation**: `Accept-Encoding` q values win; the `algorithms` order is only a same-q tie-break; no usable coding → identity (v1 never answers 406). Defaults: `algorithms: [br, zstd, gzip, deflate]`, `levels: {br: 4, zstd: 3, gzip: 5, deflate: 5}`, `min_size: 1024`, `max_size: 0`, `upstream_accept_encoding: passthrough`.
- **Landing points**: `core/build.go` — service proxy, `file_server` handler, and the `backend.cache` hit path; dynamic handlers (templates/script) are never compressed and HEAD is skipped. **Never double-compress**: an upstream `Content-Encoding` (including pre-compressed files) is passed through untouched.
- **Upstream request**: `passthrough` (default) forwards the client `Accept-Encoding` unchanged (upstream gzip ⇒ pass-through, br/zstd only when the upstream returns identity); `prefer_identity` sends `Accept-Encoding: identity` for requests that match the static-asset policy so ingress picks the coding.
- **Cache**: `backend.cache` always stores **identity** bodies and compresses per client on hits; a cached entry that is an upstream-compressed body is only served to a client accepting that coding, otherwise the request goes back to the origin. Default passthrough + upstream compression **without** `Vary: Accept-Encoding` is the risky combo — docs recommend `prefer_identity` or cache `skip_vary`.
- **Compressed headers**: set `Content-Encoding`; drop/recompute `Content-Length` (streaming chunked, `file_server`/cache hits may backfill an exact value); append `Vary: Accept-Encoding`; weaken a strong `ETag` to `W/`; drop `Content-MD5`. gzip = RFC 1952, deflate = zlib (RFC 1950).
- **Access log**: new `compress=` field, values `br|zstd|gzip|deflate|upstream|off` (`upstream` = upstream-compressed pass-through, `off` = uncompressed).
- **Tests/examples/docs** (planned filenames — reconcile with the actual files once implementation lands): `core/compression/compression_test.go` (compile/merge, negotiation, encoders, MIME, exclude paths); build/validate integration tests alongside the implementation (e.g. `core/compression_build_test.go`, `core/compression_validate_test.go`); `core/load_config_file_test.go` (compression `exclude_paths` shorthand); `examples/compression/`; `docs/guide/compression.md`, `docs/zh/guide/compression.md`; openspec `changes/0008-static-resource-compression/`.

## Security headers (`security` / `rules[].security` / `paths[].security`)

- **Profiles**: `strict`, `api`, `embeddable`, `off` — compiled in `core/security/` at prepare time; applied in `core/build.go` on service/handler/redirect/error paths.
- **Merge order**: global `security:` → `rules[].security` → `paths[].security` (when path prefix matches).
- **`api` profile** requires `cors.origins`; ingress answers **OPTIONS preflight** when CORS is active.
- **HSTS `auto`**: only on HTTPS (`TLS` or `X-Forwarded-Proto: https`). Does not override existing response header keys.
- **Admin**: global config module `security`; Host / Path overrides in rule editor sidebar **「安全」** — `RouteSecurityFormFields.tsx`.
- Docs: `docs/guide/security-headers.md`, `examples/security/profiles.yaml`.

## WAF (layer-7 guard, v1)

- **When**: After a route match in `core/build.go`, before `backend.redirect`, handler, or upstream proxy (`waf.CheckRequest` + `*waf.Profile`).
- **Package**: `core/waf/` — `CompileIngress`, `CheckRequest`, `MergePatch` / `MergeRules`, `StarterRules`, `ApplyRulePatchesFromFile` / `ApplyRulePatchesFromYAML`.
- **Config**: Typed global `waf` on `core.Config` (`rule.WAF` — no nested pointers; `go-zoox/config` cannot decode them). Per-route **`rules[].waf`** maps merge over the baseline via **`waf.ApplyRulePatchesFromFile`** (called from `cmd/ingress/run.go` and `validate.go` right after `config.Load`). In-memory `cfg` uses **`rule.Rule.WAFPatch`** (`config:"-"`).
- **Semantics**: IP deny list, optional allow gate, then regex/contains signatures (optional starters from `StarterRules()`; disable via `disable_builtin`). Global **`allow_hosts`** skips all WAF phases; per-rule **`rules[].allow_hosts`** skips that signature only when Host matches (same pattern inference as routing). Custom `waf.rules[]` entries **overlay** same-id builtins at compile time (`combineSignatureRules` / `overlayWAFRule`). Per-rule / built-in **`action`**: `block` (default), `audit` (log only, keep checking), `pass` (allow on match, stop further signatures). **`builtin_rule_actions`** sets action per built-in id. Global/per-rule **`log_only`** still maps to audit when `action` is omitted. Logs/callbacks use `block` / `audit` / `pass`. No HTTP body scanning in v1.
- **Tests / examples**: `core/waf/compile_test.go`, `eval_test.go`, `patch_test.go`, `yaml_test.go`; `examples/waf/`.

## Route-level IP allowlist (WAF IP phase)

- **Config**: `rules[].waf.allow` / `deny` (per-host), reusing the WAF IP phase — no separate module. Empty `allow`+`deny` = unrestricted (default). `deny` wins over `allow`. A non-empty `allow` gates the route: non-matching clients get **403** via `error_pages`.
- **Public paths**: `waf.allow_bypass_paths` / `rules[].waf.allow_bypass_paths` (`[]string`, global baseline + route patch like `allow`). Go regexp compiled with `^` prepended; only **canonical** paths qualify (`core/waf/eval.go` `isCanonicalRequestPath` rejects `//`, `.`/`..` segments, `\`, NUL, `%2e|%2f|%5c`). Bypass skips **only** the allow gate: `deny`, signatures, rate limits, maintenance and runtime bans still apply. `CheckRequestWithMeta` returns `{Blocked, IPAllowBypass}`; access log adds `ip_allow_bypass=1` only on a real bypass (`core/accesslog.go`). Empty/invalid regexps fail `ingress validate`; so does `allow_bypass_paths` with an empty effective `allow` (`core/validate.go`).
- **Enablement**: the route WAF must be enabled (`rules[].waf.enabled: true`, or global `waf.enabled: true`). `core.build.go` now gates on the compiled profile (`isWAFProfileActive`) instead of only global `IsWAFEnabled()`, so per-route WAF works while the global baseline is off; a runtime override (`SetWAFOverride`) still wins.
- **Validation**: `core/validate.go` rejects `rules[].waf.allow/deny` when the merged route WAF is disabled (silent no-op guard). `trusted_proxies` entries must parse as CIDR/IP; `0.0.0.0/0` and `::/0` are rejected (`core/waf/compile.go`).
- **Client IP (security-critical)**: `core/app.go` builds the zoox app with the same stack as zoox `defaults.Default()` but captures the **real TCP peer** (`core/peerip`) immediately before `middleware.RealIP()`. WAF `clientIP` (`core/waf/eval.go`) uses that peer, never a `RemoteAddr` rewritten from `True-Client-IP` / `X-Real-IP` / `X-Forwarded-For`. Precedence: `waf.trusted_proxies` (rightmost XFF hop not in trusted nets) → legacy `trust_proxy` + `xff_index` → TCP peer. **Keep `core/app.go` in sync with zoox `defaults.Default()` when upgrading zoox** (middleware + before-ready hooks).
- **Observability**: access log `waf_block=1`; WAF log `phase=ip allow` / `phase=ip deny`; WAF events `rule=ip allow`. No separate event table.
- **Admin**: route editor section「IP 白名单」(`IPAllowlistFormFields.tsx`, form slice in `configEntities.ts`, serialized to `rules[].waf` with `enabled`/`disable_builtin`/`block_status_code` managed and other WAF keys preserved); global WAF editor `trusted_proxies`; route list column and route detail summary; client-side trial mirrors the backend algorithm (`lib/ipAllowlist.ts`).
- **Tests/examples/docs**: `core/waf/trusted_proxy_test.go`, `core/waf/bypass_test.go`, `core/ip_allowlist_build_test.go`, `core/ip_allowlist_validate_test.go`, `core/peerip_middleware_test.go`, `core/admin/web/src/lib/{ipAllowlist,configEntities.ipAllowlist}.test.ts`; `examples/ip-allowlist/allow-bypass-paths.yaml`; `docs/guide/waf.md`, `docs/zh/guide/waf.md`.

## Runtime ban list (`waf_ban`)

- **What**: Operational ban list for **IP / CIDR / User-Agent**, managed in the Admin Console (安全 → 封禁名单), stored in the admin SQLite DB (`waf_ban` table). Deliberately **not** ingress config — bans never enter `ingress.yaml` or the config revision history.
- **Why not config**: the config write path (`PUT /config` → `os.WriteFile` → `Reload` → `prepare()`) recompiles ~12 subsystems, **clears the whole shared cache** (`core/prepare.go` `app.Cache().Clear()`) and **resets every rate limiter**. That is unacceptable for "ban one IP".
- **Runtime path**: `core/waf/ban.go` — `BanEntry` / `BanSet` / `CompileBans` / `BanSet.Check`. Immutable snapshot swapped via `core.(*core).SetBanSet` using `atomic.Pointer[waf.BanSet]`; readers are lock-free and never see a partial set. Admin service `SyncToCore()` recompiles from the DB after every write, **synchronously**, so a 200 response means the ban is already enforced.
- **Evaluation**: `core/build.go` checks the ban set **after routing, before rate limiting and WAF**. Order matters twice: banned clients get **403** not **429**, and the check is **independent of `waf.enabled`** (an emergency "turn WAF off" must not drop bans). Bans **take precedence over `rules[].waf.allow`**.
- **Client IP**: `BanSet.Check` calls the WAF's `clientIP` (real TCP peer via `core/peerip`, then `waf.trusted_proxies`). Never reuse `core/ratelimit`'s separate RemoteAddr/XFF logic — the same request would resolve two different IPs.
- **TTL**: expiry is evaluated **at check time**, not compile time, so an expired ban stops matching instantly with no job and no recompile. `CompileBans` loads all enabled rows; `SyncToCore` filters already-expired ones in Go (SQLite stores `expires_at` as a local-time string, so SQL time comparison is off by the zone offset).
- **Observability**: access log adds **`ban_block=0|1`** right after `waf_block`; the two are independent (`ban_block=1 waf_block=0` on a ban hit). WAF events use `action=ban`, `rule=ban:<kind>` (`ban:ip`, `ban:ip_cidr`, `ban:ua_contains`, `ban:ua_regex`). The WAF page action filter includes a `ban` option; `lib/wafRuleTooltip.ts` `resolveBanRule` synthesizes rule details for `ban:*` ids (otherwise the tooltip wrongly said "rule definition not found", since ban rules never exist in the config catalog).
- **Guardrails (server-side, UI only mirrors)**: banning an address inside `waf.trusted_proxies` is rejected (`trusted_proxy:` error) — it is the LB itself; permanent bans need `confirm_permanent: true`; `ua_regex` must compile; duplicate active `kind`+`value`+`hosts` is rejected. Error codes are message prefixes on the shared `{code,message,result}` envelope.
- **Hit counting**: the request path never writes to the DB. `BanHitCallback` increments an in-process counter; the admin app flushes to `waf_ban.hits` every 30s (`FlushBanHits`).
- **Limits**: **single replica only** — only the admin process that received the API call injects into its own `CoreInstance`; multi-replica sync is not implemented. UA bans are bypassable (client-controlled). No automatic banning.
- **Admin API**: `GET/POST /api/v1/waf/bans`, `GET/PATCH/DELETE /api/v1/waf/bans/:id`, `POST /api/v1/waf/bans/preview`. Audit actions `waf.ban.add|renew|remove` with the real operator from `auth.UsernameFromContext`.
- **Admin UI**: `core/admin/web/src/pages/WAFBansPage.tsx` + `components/ban/{BanDrawer,BanDetailDrawer,BanBulkDrawer}.tsx` + `lib/wafBan.ts`; event rows in `WAFPage.tsx` gain 封禁 IP / 封禁 UA. `lib/wafBan.ts` `goRegexToJS` translates Go regexp syntax (`(?i)`, `(?P<name>…)`, POSIX classes) because JS `RegExp` rejects it while the backend accepts it.
- **Tests/examples/docs**: `core/waf/ban_test.go`, `core/ban_build_test.go`, `core/admin/service/waf_ban_test.go`, `core/admin/app/waf_ban_api_test.go`, `core/admin/web/src/lib/wafBan.test.ts`; `examples/waf-ban/`; `docs/guide/waf.md`, `docs/zh/guide/waf.md`; openspec `changes/0003-waf-runtime-ban-list/`.

## Maintenance mode

- **When**: After route match and WAF in `core/build.go`, before redirect/handler/upstream (`maintenanceDecision` + `writeMaintenanceResponse`).
- **Global**: Top-level `maintenance:` (`core/config_maintenance.go`) — `hosts[]` with optional per-entry `window.start` / `window.end` (RFC3339), default 503 copy, and `bypass`.
- **Route-level**: `rules[].backend.service.maintenance` only (host-level **service** backend); `scope: all | listed`; listed hosts use the same entry shape as global `hosts`.
- **Host entries**: Plain string or `{ host, window }` via `service.MaintenanceHostList.UnmarshalYAML` (`core/service/maintenance_hosts.go`). **`window.start` and `window.end` are required** on every `maintenance.hosts[]` entry and on **`service.maintenance.window`** when `enabled: true` and `scope: all`.
- **Runtime**: `compiledMaintenanceHostList.MatchActive(hostname, now)` — host pattern match **and** per-entry window; rule `scope: all` uses `service.maintenance.window`. Global and route hits merge bypass; route `title` / `subtitle` / `retry_after` override global when the route maintenance triggered.
- **Logs**: Access log `maintenance_block=1` on 503 maintenance responses; maintenance responses send configurable **`response_header`** (default **`X-Ingress-Maintenance: 1`**). When the matched host entry has **`window`**, also **`X-Ingress-Maintenance-From`** / **`X-Ingress-Maintenance-Until`** (RFC3339 from `window.start` / `window.end`).
- **Status probe**: `GET {maintenance.status_path}` (default `/_/ingress/status`) returns JSON ok/maintenance for the request Host; uses same `response_header` as 503. Optional **`status_response`** (`ok` / `maintenance` JSON templates with `${host}` / `${title}` / `${retry_after}` placeholders).
- **Tests / examples**: `core/maintenance_test.go`, `core/maintenance_build_test.go`, `core/service/maintenance_hosts_test.go`; `examples/maintenance/` (`global-always-on.yaml`, `global-bypass.yaml`, `route-scope-all.yaml`, `route-scope-listed.yaml`, `ingress.yaml`). Docs: `docs/guide/maintenance.md`, `docs/zh/guide/maintenance.md`, `docs/examples/maintenance.md`.

## Auth exclude paths (`auth.exclude_paths`)

- **What**: keep `auth` enabled for the whole service but let ordered request paths skip authentication (health probes, third-party callbacks, static assets, public pages). Configured on `rules[].backend.service.auth` and `rules[].paths[].backend.service.auth` (fallback too).
- **Schema**: `exclude_paths` is an ordered list; each entry is a scalar shorthand or `{ match, match_type }`. `match_type: auto` (default) infers: regexp metacharacters `( ) [ ] ^ $ | + ? \` → **regex**; trailing `/` or `*` → **prefix** (`*` stripped); otherwise **exact**. Explicit values: `exact | prefix | regexp`.
- **Semantics**: first match wins; matched against `ctx.Path` only (no query, case-sensitive); skips the auth stage **including OAuth2/OIDC session redirect** and `ValidateAuth`, but bans / rate limits / WAF / maintenance / security headers / upstream proxy still apply. Non-canonical paths (`//`, `.`/`..`, `\`, NUL, `%2e|%2f|%5c`) fail closed. Access log adds `auth_skip=1` only on a real skip.
- **Validation** (`core/auth_exclude.go` `compileAuthExcludePaths`, wired from `validateServiceAuth`): empty/invalid entries; unknown `match_type`; invalid regexp; `exclude_paths` with `enabled: false` or empty `type`; entries matching auth callback (`CallbackPaths()` = default `/oauth2/callback` + oauth2/oidc `redirect_url` path; exact ignores trailing `/`, prefix uses `HasPrefix`, regexp probes callback and callback+`/`); entries matching every path (prefix `/`, regexp matching all probes); duplicates by `match_type+match`. `core/prepare.go` calls `compileAllAuthExcludePaths` after backend-cache compilation.
- **Build gate**: `core/build.go` computes `authSkip := authEnabled && authExcludePathMatches(&serviceIns.Auth, path)` and guards **both** the session-flow switch and `ValidateAuth`; service access-log meta carries `AuthSkip`.
- **Config loading quirk**: `go-zoox/tag` v1.3.5 panics when decoding a scalar sequence item into `[]struct` (`reflect.Set: value of type string is not assignable …`). Ingress therefore loads YAML via `core.LoadConfigFile` (`core/load_config_file.go`), which rewrites scalar `exclude_paths` entries to `- match: …` nodes before `config.Load`. All config entry points (run, SIGHUP reload, validate, metrics-migrate, admin reload) must use it. The same latent bug exists for `maintenance.hosts` scalars (out of scope).
- **Compiled type**: `service.AuthExcludePathCompiled` lives in `Auth.CompiledExcludePaths` (`config:"-"`); it carries custom JSON marshal/unmarshal (`pattern` string) so the compiled matcher survives the `ctx.Cache()` JSON round-trip for the routing matcher cache.
- **Admin**: `lib/configEntities.ts` maps `auth_exclude_paths`, `lib/authExcludePaths.ts` mirrors inference/validation, `AuthFormFields.tsx` renders the ordered editor + trial + YAML preview; `backendSaveDisabled` blocks save on error-level issues. Route rows get ` · 免认证 N` from `core/admininspect.go`, route detail exposes `auth.exclude_paths` / `auth.exclude_count` (`core/admin/handler/route_detail.go`).
- **Tests/examples/docs**: `core/auth_exclude_test.go`, `core/auth_exclude_validate_test.go`, `core/auth_exclude_build_test.go`, `core/load_config_file_test.go` (shorthand normalization for rule/path/fallback, plus untouched-config case); `examples/authentication/exclude-paths.yaml`; `docs/guide/authentication.md`, `docs/zh/guide/authentication.md`; openspec `changes/0005-auth-exclude-paths/`.

## Runtime scenarios (`scenarios`)

- **Schema (方案 C)**: `scenarios.active` + `scenarios.items[]` with per-item `overlay`. Reserved **`default`** active id = root config, no overlay merge; do not put `id: default` in `items[]`.
- **Apply path**: `FinalizeLoadedConfig` → `enrichScenariosFromYAML` (overlay maps from raw YAML) → `ValidateScenariosConfig` → `ApplyScenarios` (`core/scenario.go`, `core/scenario_yaml_load.go`, `core/load_config.go`).
- **Overlay merge**: top-level `cache`, `rate_limit`, `waf`, `maintenance`, `security`; `rules` — exact `host` string → deep-merge into that row; else insert new rule **before** the first baseline rule that would match the overlay host (preserves first-match routing).
- **Override**: env **`INGRESS_SCENARIO`** wins over `scenarios.active`.
- **Admin**: `GET /api/v1/scenarios`, `PUT /api/v1/scenarios/active`; console **维护 → 场景管理** (`core/admin/web/src/pages/ScenariosPage.tsx`); config module `scenarios`.
- **Tests / examples**: `core/scenario_test.go`, `core/scenario_yaml_test.go`, `core/admin/web/src/lib/scenarios.test.ts`; `examples/scenarios/`. Docs: `docs/guide/scenarios.md`, `docs/zh/guide/scenarios.md`, `docs/examples/scenarios.md`.

## Redirect and config validation

- Route redirect (`rules[].backend.redirect` and path backends): evaluated before proxy/handler in `core/build.go`. **`backend.type`** is **`service`**, **`handler`**, or **`redirect`** (`core/constants.go`). **`inferBackendTypes` / `inferRuleBackends`** (`core/backend_type.go`) run during **`prepare`** and **`ingress validate`**, inferring the type when `type` is omitted and exactly one of service/handler/redirect blocks looks configured; otherwise validation demands an explicit `backend.type`. Each typed backend permits only its matching block (`core/validate.go`). **`expandRedirectURL`** (`core/match.go`) applies `${host.N}`/`${path.N}`/`$1`-style templates in redirect URLs (aligned with service naming). Redirect status uses **`duration`** (`temporary`|`permanent`) + **`preserve_request`** → **302/301/307/308** (`core/redirect.go`); legacy **`permanent`** / **`with_origin_method_and_body`** still accepted. Same semantics on **`https.redirect_from_http`**. Admin UI: `RedirectFormFields.tsx` / `redirectForm.ts`.
- **Redirect path handling** (`finalizeRedirectURL`, `core/match.go`): **host-level** redirects (`rules[].backend.redirect`, global `fallback`) keep the request path **and query** when `redirect.url` has no path of its own (host only or `/`); **path-level** redirects (`paths[].backend.redirect`) default to the `url` **as configured** and keep path+query only with **`preserve_path: true`** (accepted by `validateRuleRedirect` on path backends only). A `url` that already contains a path is always used as written. Forced HTTP→HTTPS (`https.redirect_from_http`, `buildHTTPSRedirectURL`) always keeps the request path.

## OAuth2 login site base url (`oauth2.base_url`) — 2026-12-02

- **One field, two auth paths**: route-level `rules[].backend.service.auth.oauth2.base_url` (`service.OAuth2Auth.BaseURL`) and console login `admin.auth.oauth.base_url` (`admincfg.AuthOAuth.BaseURL` / `core.AdminAuthOAuth.BaseURL`). Empty = legacy default (`https://login.zcorky.com` for doreamon), so unset behavior is byte-identical.
- **Consumers**: `core/service/auth_oauth2.go` `newOAuth2Client` and `core/admin/auth/auth.go` `newOAuthClient` pass `BaseURL` into `gozooxoauth2.Config`; doreamon endpoints are derived upstream (`github.com/go-zoox/oauth2` v1.10.0 `doreamon.NewConfig` → `{base}/v2/authorize`, `/token`, `/user`). Do **not** re-derive endpoints in ingress — bump the upstream dependency instead.
- **Validation** lives in `core/oauth2url` (shared, no config deps): `Supports` = doreamon/auth0/okta, `Required` = auth0/okta, `Normalize`/`Effective` (absolute http(s), host required, no query/fragment/userinfo, trailing `/` trimmed), `Validate`. Wired into `core/validate_auth_ratelimit.go` `validateServiceAuth` (route level) and both admin config `Validate` methods (startup + reload fail fast). Configuring `base_url` for any other provider is an error; auth0/okta **require** it (without it the upstream used to build `/authorize` — broken).
- **UI**: `AuthFormFields.tsx` shows the field only for those three providers; `ConfigModuleForm.tsx` shows it in the console-login section; `configEntities.ts` maps `auth_oauth2_base_url` ↔ `auth.oauth2.base_url` (empty is omitted). `core/admin/static/dist` is gitignored — release builds need `make -C core/admin web`.
- **Tests**: `core/oauth2url/oauth2url_test.go` (tables), `core/service/auth_oauth2_baseurl_test.go` (302 Location via `doreamonTestService` + `serveOAuth2`), `core/validate_auth_oauth2_baseurl_test.go`, `core/admin/config/auth_test.go` `TestAuthValidateOAuthBaseURL`, `core/admin/auth/baseurl_test.go`, `core/admin_auth_test.go` `TestAdminAuthValidateOAuthBaseURL`, `core/admin/web/src/lib/configEntities.oauth2BaseURL.test.ts`.
- **Pitfalls**: `oauth2.Normalize` must reject query/fragment — otherwise a redirect would carry a stale tenant (`?tenant=1/v2/authorize`); `create.Create` drops `BaseURL` for doreamon (upstream fixed in v1.10.0 via `doreamon.NewConfig`), and for auth0/okta an empty BaseURL silently yields `/authorize` instead of failing validation.

## OAuth2 authorization loop breaker (`auth.oauth2.loop_breaker`) — 2026-12-11 (v1.26.2 redesign)

- **Why**: production incident — 4 self-hosted ingress consoles looped `/` → provider `/authorize` → `/oauth2/callback` → `/` for **42h** in one browser (≈49 authorize/min, 0 handled callbacks, 3172 authorization codes, 1 consumed). The v1.22.1 `r1.` one-shot retry cannot help: it needs the callback to be *handled* to notice a stale state, and in this loop the callback never reached ingress, so the retry chain was never established. Any cause of a lost callback (oversized/broken session cookie, replicas with different `secret_key`, callback swallowed by routing, extension interrupting navigation) turned into an infinite 302 loop.
- **v1.26.2 redesign (why v1.26.1 was wrong)**: v1.26.1 tripped after 3 counted requests and answered the trip with a **401 dead-end page**; it counted **every** request, so the favicon fetched for that page itself consumed budget and normal users hit the page after two refreshes. v1.26.2: only **top-level browser navigations** count, the **first** trip performs an **automatic recovery + one-shot retry**, and the page is shown only when the retry fails again. Callbacks that fail (stale state, missing code/state, provider error) now **restart the login** instead of dead-ending at 401; the old `/?_ingress_oauth2_retry=1` / `r1.` retry marker is **removed**.
- **What**: before any unauthenticated 302 login redirect, `checkOAuth2LoopBreaker` counts redirects in cookie **`ingress_oauth2_bounce`** (base64 JSON `{count,first_ts}`, MaxAge **600**, HttpOnly/Lax/Secure on https; legacy session key `sessOAuth2Bounce` read-only fallback) and trips on the `(max_redirects+1)`-th counted navigation within `window_seconds`. **Only navigations count** (`isOAuth2BrowserNavigation`: GET/HEAD; `Sec-Fetch-Dest: document` or `Sec-Fetch-Mode: navigate`, else HTML `Accept` not JSON/static asset; `isOAuth2StaticAssetPath` excludes favicon/JS/CSS/images/media). Subresources and API/JSON requests never consume budget and never trip.
- **Two-phase trip** (`core/service/auth_oauth2_loop_breaker.go` `tripOAuth2LoopBreaker`): first trip deletes the gateway session cookie (`deleteOAuth2SessionCookie`), clears the flow cookie, sets short-lived marker **`ingress_oauth2_loop_trip`** (MaxAge 300), resets the counter, records `oauth2_loop_recovered_total`, and returns `OAuth2LoopBreakerError{Recover:true, RecoveryURL}` — `core/build.go` answers **302** with **`X-Ingress-Auth-Recover: 1`** back to the requested page (callback requests recover to `/`, replaying the callback would be stale). If the retry fails again (trip marker present), the next trip returns the final error: **401** via `core/auth_loop_page.go`, header **`X-Ingress-Auth-Loop: 1`**, no `Location`, records `oauth2_loop_breaker_total`. Counter cleared by `completeOAuth2Login`, when an authenticated session is observed, and on logout.
- **Callback completion**: `ValidateOAuth2` step 3 calls `beginOAuth2Login` (breaker → client → state → `saveOAuth2FlowFor` → `oauth2_authorize_redirect_total` → `Authorize`). `handleOAuth2Callback` missing `code`/`state` or provider error → log `auth.oauth2.callback_incomplete` (`reason=provider_error`/`reason=missing_code_or_state`) + `oauth2_callback_incomplete_total` + `restartOAuth2Login("callback_incomplete")`; stale state → `recoverOAuth2StaleState` (delete session/flow cookie, `oauth2_callback_state_miss_total`) + `restartOAuth2Login("stale_state")`. `restartOAuth2Login` returns the final page error when `hasOAuth2LoopTripCookie` (bounds an endless restart), otherwise logs `auth.oauth2.login_restart` + `oauth2_login_restart_total` and begins a fresh login for `/`.
- **Config** (`core/service/service.go` `OAuth2Auth.LoopBreaker`, zero values = defaults): `loop_breaker.enabled` default **true** (`*bool` nil), `max_redirects` default **6**, `window_seconds` default **60**. A healthy login redirects once; 6/60s leaves headroom and never trips a working login. `core/validate_auth_ratelimit.go` rejects negative values. OIDC session flow copies the same config (`core/service/auth_oidc.go`).
- **Flow cookie** (`auth.oauth2.cookies`, `core/service/auth_oauth2_flow_cookie.go`): `state → originalURL` lives in cookie **`ingress_oauth2_flow`** (HttpOnly, `Secure` only on https, `SameSite=Lax`, `Max-Age 300`, max **8** flows / **1536B**, redirects sanitized to same-origin relative paths). Callback reads the cookie first then legacy session `ingress_oauth2_flows` (rolling upgrade); `takeOAuth2Flow` clears both; `recoverOAuth2StaleState` clears the flow cookie. `cookies.flow_cookie` default **true**; `false` restores session storage.
- **Session budget**: `estimateOAuth2SessionCookieBytes` estimates the real `Set-Cookie` size (base64 of the AES-CFB JSON, cookie name + attributes + 256B headroom). Above `cookies.max_bytes` default **3584** (= 4096 − name/attrs/margin) it trims flows to the newest 1 then user JSON to `{id,username}` and logs `auth.oauth2.metric name=oauth2_session_trimmed_total`. `max_bytes` 1..1023 is rejected by validation.
- **Metrics** (`core/service/auth_oauth2_metrics.go`, exposed in admin `GET /api/v1/metrics/overview` as `auth_oauth2`, `core/admin/service/metrics.go`): `oauth2_authorize_redirect_total`, `oauth2_callback_ok_total`, `oauth2_callback_state_miss_total`, `oauth2_callback_incomplete_total`, `oauth2_exchange_failure_total`, `oauth2_loop_recovered_total`, `oauth2_loop_breaker_total`, `oauth2_login_restart_total`, `oauth2_session_trimmed_total`. Key events (state miss, loop recovered, loop breaker, session trim) also log `auth.oauth2.metric name=<metric> value=1 host=… path=…`; the rest are available through the metrics API.
- **Loop signature for ops**: `oauth2_authorize_redirect_total` rising with flat `oauth2_callback_ok_total`; `oauth2_loop_recovered_total > 0` means the breaker cleaned up and retried once; `oauth2_loop_breaker_total > 0` means it stopped. `X-Ingress-Auth-Recover: 1` / `X-Ingress-Auth-Loop: 1` mark the two phases. Do not "just clear cookies": check shared `secret_key`, callback routing (path-level auth must cover `/oauth2/callback`), and provider-side client registration (e.g. missing `oauth2.base_url` sends users to the wrong login site, which redirects back without code/state → restart → repeated failures → page).
- **Tests**: `core/service/auth_oauth2_loop_breaker_test.go` (recovery then page, subresources don't count, window expiry, reset on login, disabled, nav detection), `core/service/auth_oauth2_flow_cookie_test.go`, `core/service/auth_oauth2_session_budget_test.go`, `core/service/auth_oauth2_session_test.go` (stale/callback-without-code/provider-error restarts, repeated failures bounded), `core/build_auth_loop_test.go` (full two-phase HTTP), `core/build_test.go` (`TestBuild_OAuth2_Callback_StateMismatch_RestartsThenStops`, custom callback path). Build tests need `cfg.SecretKey` set, otherwise zoox generates a per-request session key and nothing persists across requests; service-level `serveOAuth2` helpers must send navigation headers or the breaker will not count.
- **Docs**: `docs/guide/authentication.md` and `docs/zh/guide/authentication.md` → "SSO 授权循环熔断与排障"; openspec `changes/0007-auth-oauth2-loop-recovery/`.

## Error pages & upstream failure status mapping (`error_pages`) — 2026-12-13

- **Single pipeline**: `core/error_pages.go` compiles built-in pages for **401/403/404/500/502/503/504** (`compileErrorPages` in `prepare` → `c.errorPages`), overridable per status via `error_pages.pages["<status>"]` (`type: builtin|file|inline`, builtin `title`/`subtitle`; file paths resolved by `resolveErrorPagePaths`). `error_page_expose_details` (default **false**) adds host/path/method/reason. `writeErrorPage` applies security headers, negotiates HTML vs JSON from `Accept` (`requestPrefersJSON`, `core/error_page_negotiate.go`), sets `Content-Type`, then `ctx.HTML`/`ctx.String`. Built-in markup: `ingressErrorPageHTML` (`core/error_page.go`).
- **DNS lookup failure classification** (`core/build.go`, after auth): `serviceIns.CheckDNS()` errors are classified with `service.IsNotFound(err)` (`core/service/dns.go`, `errors.As(*net.DNSError).IsNotFound`): **NXDOMAIN → 404** (routing miss — the configured upstream does not exist, including exact hosts and the `@@fallback` synthetic rule), any other resolver failure → **503**. Do not reintroduce a `matchedRule.HostType == exact → 503` split; that inverted not-found and unavailable.
- **Proxy runtime failures render pages** (the proxy section in `core/build.go` sets `cfg.OnError`): go-zoox/proxy reports dial/handshake/plugin failures through `OnError`, and its default writes a **bare text body** (`"Service Unavailable"` on `connection refused`, plain 502 otherwise). ingress maps the error with `proxyRuntimeErrorStatus` (`core/error_pages.go`): `proxy.HTTPError` status passthrough → **404** for `net.DNSError.IsNotFound` → **503** for `syscall.ECONNREFUSED` / `"connection refused"` → **504** for `context.DeadlineExceeded` / `net.Error.Timeout()` → **502** otherwise; then renders the error page and emits an access-log line (`upstream_status=<status>`, `upstream_response_length=-1`) so failures reach admin metrics. Guard: skip when `ctx.Writer.Written()` (hijacked / WebSocket responses already started).
- **One retry before the first byte** (`core/proxy_retry.go`, wired in `ingressProxy` in `core/error_pages.go`): `serveUpstreamProxyWithRetry` intercepts `proxy.Config.OnError` (OnError only records the error), then re-runs `proxy.New(cfg).ServeHTTP` once. Retry is allowed only for bodyless **GET/HEAD** (`proxyRetryEligible`), never for upgrade requests, never after `ctx.Writer.Written()`, never after 5s, and only for retryable transport errors (`proxyErrorRetryable`: reset/refused/EPIPE/EOF/temporary DNS — **not** timeouts, not `proxy.HTTPError`, not upgrade/protocol-switch). Delay 100ms; the final failure still calls the saved OnError, which renders the page and logs. Request state (`proxyRunState`) rides on `ctx.Request` context value because zoox `ctx.Set` is a **header** alias, not a store.
- **Failure observability**: access log gains conditional `upstream_attempt=<n>` (only when >1) and `upstream_error=<kind>` (`connection_reset|connection_refused|broken_pipe|eof|timeout|dns_not_found|dns_error|tls_handshake|upgrade|other`, `core/accesslog.go` + `logUpstreamFailure` in `core/accesslog_emit.go`). Process counters `core/proxy_metrics.go` (`GetProxyMetrics`) are exposed by admin as `GET /api/v1/metrics/overview` → `proxy_upstream` (`core/admin/service/metrics.go` `ProxyUpstream`, wired in `withOAuth2Metrics`).
- **Upstream responses are never rewritten**: an origin 503 keeps its own body (covered by `core/error_pages_proxy_test.go`). Only failures *inside* ingress get the ingress page.
- **Upgrades & cancellations**: protocol upgrades (WebSocket/h2c) get the normal mapped error page until the switch succeeds — only a hijacked response is skipped (`ctx.Writer.Written()` is set by zoox `ResponseWriter.Hijack`). Upgrade requests are still **excluded from retry**. `proxyErrorIgnorable` skips `context.Canceled` (SSE/streaming client disconnect) so it neither renders a page nor counts as an upstream failure (covered by `TestBuild_UpgradeRequestUpstreamFailure_Renders503ErrorPage` / `TestProxyErrorIgnorable`).
- **Tests / docs / examples**: `core/error_pages_test.go`, `core/error_pages_proxy_test.go` (`proxyRuntimeErrorStatus` table + 404/503/JSON/upstream-passthrough build tests), `core/proxy_retry_test.go` (kind/retryable/eligible tables + RST-once-then-200 build test, persistent-RST 502 test, POST-not-retried test, access-log field test), `core/service/dns_test.go` (`IsNotFound`); `examples/error-pages/`; `docs/guide/error-pages.md`, `docs/zh/guide/error-pages.md`.

## Docs and tests

- Runnable YAML samples live under repo-root `examples/` (topic subdirs); `docs/examples/` and `docs/zh/examples/` embed them via VitePress 1 snippet lines `<<< @/../examples/...` (path only; optional `{yaml}` in braces—do not add a trailing space + `yaml`, it is parsed as part of the filename).
- User-facing behavior: `docs/guide/routing.md` (EN), `docs/zh/guide/routing.md` (ZH), WAF in `docs/guide/waf.md` / `docs/zh/guide/waf.md`, TLS and HTTP/2–3 in `docs/guide/ssl-tls.md` / `docs/zh/guide/ssl-tls.md`, routing/config snippets in `docs/guide/configuration.md` / `docs/zh/guide/configuration.md`, and access-log field notes in those same configuration docs.
- Inference and compile behavior: `core/compile_test.go`, `core/compile.go` (`effectiveHostType`, `hostLooksLikeRegexp`).
- Config validation (`ingress validate`): `core/validate.go`, `core/validate_test.go`.
- Redirect and auth/header constants behavior: `core/build.go`, `core/constants.go`, `core/build_test.go`.
- OAuth2 login site base url (route + console login): `docs/guide/authentication.md`, `docs/zh/guide/authentication.md`, `examples/authentication/oauth2-doreamon.yaml`.
- Protocol wiring and logging: `core/build.go`, `core/build_test.go` (`TestBuild_HTTP2HTTP3ZooxConfig`, `TestBuild_AccessLogExtraFields_WithTLS`, `TestBuild_AccessLogExtraFields_WithoutTLS`).

## Admin console (`core/admin/`)

- **Config**: `admin:` section in `ingress.yaml` (`admin.enabled`, `port`, `database`, `web`).
- **Stack**: `core/admin/web` — React + TypeScript + Vite + pnpm; `core/admin` — go-zoox HTTP API, gormx + SQLite (`audit_log`, `waf_event`, `config_revision`).
- **Ingress integration**: starts with `ingress run` when `admin.enabled: true`; reads/writes the same ingress config file; `POST /api/v1/reload` validates then in-process reload. Route list / dry-run match use `core.ListRouteRows` and `core.PreviewMatch` (`core/admininspect.go`).
- **Render errors must not blank the console**: `components/ErrorBoundary.tsx` is mounted twice — top-level in `main.tsx` (`scope="控制台"`) and per-route inside `layout/AppLayout.tsx` around `<Outlet key={location.pathname}>` (`scope="页面"`, remounts on path change). A render throw now shows the message + component stack with 重试/刷新/复制 buttons instead of unmounting the tree to a white page. **Do not assume API fields exist**: normalize payloads at the data boundary (see `normalizeBanRow` / `normalizeBanRows` in `lib/wafBan.ts`, wired into `api/client.ts` for `/waf/bans*`) — Go nil slices serialize as `null`, and one unchecked `.length`/`.map` on them is enough to white-screen a page.
- **Dev**: `ingress run -c examples/admin-console/ingress.yaml` + `cd core/admin/web && pnpm dev` (proxy `/api`). **Build**: `cd core/admin && make build`. Demo config: `examples/admin-console/`.
- **Route duplicate**: route list row **「高级」→ 复制路由**（菜单置顶）and route detail header **复制路由** (`/routes?copy=<ruleIndex>` deep link, cleared after opening) open the rule drawer in copy mode. Copy is a client-side **`rules` module doc** operation — deep clone the source row, `suggestCopyHost` generates the new Host, then the normal **保存与发布** diff/publish path applies; **no backend API / YAML schema change**. Host suggestion: `api.example.com` → `api-copy.example.com`; collisions walk `-copy-2`, `-copy-3`…; wildcard keeps the `*.` prefix and patches the label after it; regex hosts are **not** renamed (manual confirmation). A duplicate Host blocks create (`copyHostValidation`: first-match shadowing makes the copy unreachable) and shows a field-level error naming the conflicting rule. Default placement is right after the source row (switchable to list end); `enabled` follows the source. Post-create: row flash (~3.2s), 8s undo bar (`RulesEditor`), existing dirty badge → save/publish diff. Helpers: `core/admin/web/src/lib/configEntities.ts` (`suggestCopyHost`, `copyHostValidation`, `copyHostWarning`, `insertCopiedRule`, `cloneRuleRow`), `EntityRowActions.leadingMenuItems`; tests `configEntities.copy.test.ts`; prototype `prototypes/route-copy/`.

### Local run (agents — start + verify)

After code changes that touch admin API, metrics rollup, or web UI, **start services and smoke-check** unless the user asked read-only questions only.

**1. Free ports** (prior `go run` / Vite often still bound):

```bash
lsof -ti :8080 -ti :9080 -ti :5173 | xargs kill 2>/dev/null
```

**2. Start backend** (repo root; needs **`adminui`** tag for embedded UI, or use Vite dev):

```bash
go run -tags adminui ./cmd/ingress run -c examples/admin-console/ingress.yaml
```

- Gateway **8080**, Admin **9080** (`examples/admin-console/ingress.yaml`).
- Wait for log line `Admin started at http://…:9080`.
- Exit **143** on Vite/ingress usually means the process was **killed** (restart, port clear), not a compile failure.

**3. Start frontend dev** (optional; hot reload, proxies `/api` → 9080):

```bash
cd core/admin/web && pnpm dev
```

- UI: **http://127.0.0.1:5173/** — prefer this over 9080 when iterating on charts.
- If only API checks are needed, step 3 can be skipped when using `-tags adminui`.

**4. Smoke verify**

```bash
curl -s -o /dev/null -w '%{http_code}\n' http://127.0.0.1:9080/api/v1/status   # expect 200
curl -s 'http://127.0.0.1:9080/api/v1/metrics/overview?window=15m' | head -c 200
```

- Overview `source` should be `rollup_live` / `rollup_hybrid` when embedded core is running.
- **`metrics-migrate` or rollup code changes require ingress restart** so `LoadRollupFromDB()` picks up SQLite (`examples/admin-console/admin.db`).

**5. Demo traffic** (optional):

```bash
python3 examples/admin-console/scripts/live_traffic.py --users 25 --rps 15
```

**6. Historical metrics backfill** (does **not** run on startup):

```bash
go run ./cmd/ingress metrics-migrate -c examples/admin-console/ingress.yaml --since 1d
```

- Overwrites **per minute** from access.log (idempotent). Default `--since` without flag = 26h.
- **`--since`/`--until`**: durations like `24h`, **`7d`** (day suffix supported); or RFC3339.
- Do **not** commit `examples/admin-console/access.log` / `error.log` (runtime, huge).

**Pitfalls**

- **15m window** only shows the last 15 minutes; migrated morning data appears under **1h / 24h**.
- access.log may have **gaps** (no lines ⇒ empty timeline slots); not always a migrate bug.
- Plain `go run` without **`adminui`** serves API-only stub on 9080; run `make -C core/admin web` before release builds.
- **Logs API**: `GET /api/v1/logs` supports `offset` (byte tail), `cache_hit`, `waf_block` filters for live monitoring.
- **Overview metrics**: `GET /api/v1/metrics/overview` prefers in-process `MetricsRollup` (`rollup_live` / `rollup_hybrid` / `rollup_persisted` in JSON `source`); falls back to access log tail (`access_log`) only when Admin runs **without** embedded core. With `CoreInstance`, **`liveHook`** skips all access.log tail parsing for overview (cap **8k** entries / **30m**); async `AsyncRollupRecorder` on the request path. **Startup does not import access.log** — use `ingress metrics-migrate -c …` to backfill SQLite minute buckets from historical logs (**overwrite per minute from log**, idempotent re-run; use `--replace` to delete a range first). Runtime flush still **merges** into the current minute. Persisted minute buckets synthesized with a hard cap (**8**/bucket, **2k** total). Builtin job `purge_metrics_buckets`. Response includes **`host_timeline`** (Top 16 hosts + `Other` request counts per timeline bucket) from live per-request rollup rows; SQLite minute buckets alone do not carry per-host series yet.
- **Cache / TLS API**: `GET /api/v1/cache/overview`, `GET /api/v1/tls/certs` (x509 metadata from cert files).
- **Scheduled jobs**: top-level `jobs:` (built-in ops + `items[]` custom `http_call`/`script`; `command` is a legacy alias); policy `admin.jobs` (`allow_command`, `command_allowlist`, …). UI `/jobs`; cron reload on config publish/reload and jobs API writes; run history in SQLite `job_run`. Docs: `docs/guide/jobs.md`, `examples/jobs/`.
- **Static prototype** (no backend): `prototypes/admin-console/`.

## Admin log reading limits — 2027-01-01 (v1.26.6)

- **Incident**: the YSS ingress container (4 GiB limit) was OOM-killed / the host rebooted because opening the admin **Logs** or **Cache** page made the Go process read the whole `access.log` (7.6 GB, 14.7M lines) into a `[]string`: `tailLogFile`/`TailAccess`/`DistinctHosts` scanned from byte 0, and `tailSinceOffset` did `io.ReadAll` from the offset to EOF. `GET /api/v1/logs` (Logs page, offset=0), `GET /api/v1/logs/hosts`, `GET /api/v1/cache/overview`, `GET /api/v1/investigate`, route/service detail metrics and `GET /api/v1/logs?ri=&pi=` are all affected. Never reintroduce whole-file reads for admin log paths.
- **Bounded reader** (`core/admin/service/logs.go`): `tailFilteredLines` reads a growing window **from the end** of the file (starts at 64 KiB, ×4, capped at `maxLogTailScanBytes` = **16 MiB**; at most `maxLogTailLines` = **50,000** lines returned). `tailLogFile`/`TailAccess`/`DistinctHosts`/`TailIngressAccess` all go through it — no `bufio.Scanner` over the whole file. `splitTailWindow` drops the first (partial) line when the window starts mid-file.
- **Incremental `offset`**: `tailSinceOffsetWithBudget` reads at most `maxLogIncrementalBytes` = **2 MiB** per request and returns `Offset` after the last **complete** line (`\n`); a trailing partial line is left for the next poll; an `offset` in the middle of a line skips that fragment (`skipLogLineRemainder`); `offset > size` (truncated/rotated log) restarts from 0. Snapshot queries still return `Offset = file size` with the last N lines, and the mid-line skip prevents duplicate fragments on the next incremental read.
- **Concurrency**: `logReadSlots` (buffered channel, **4**) limits parallel log scans so multiple admin tabs cannot multiply the per-request budget. All limits live in `logs.go`; tests in `logs_tail_test.go` (budget/filter/partial-line/truncation/mid-line offset/bounded allocation) and `core/admin/app/logs_api_test.go` (4 MiB log via real `/api/v1/logs`, `/logs/hosts`, `/cache/overview`).
- **Trade-off**: a single tail query only covers the newest 16 MiB (~30k lines for typical access-log lines). The old "scan everything" behaviour for route/service detail 24h windows is intentionally gone; for wider history use `ingress metrics-migrate` / SQLite rollup, not whole-file tail reads.
- **Operational**: rotate `access.log` / `error.log` (they reached 7.6 GB / 643 MB in 19 days without rotation). The zoox file transport opens logs with `O_APPEND`, so `logrotate` `copytruncate` is safe; a plain `mv` while the process is running keeps writing to the moved inode until the process restarts.

## Verification

- From repo root: `go test ./core/...` (or narrow with `-run`). If the environment cannot reach the module proxy, try `GOPROXY=off` when modules are already cached.

### Admin web build (release gate)

GoReleaser (`.goreleaser.yaml` `before.hooks`) and Docker run **`make -C core/admin web`** before `go build -tags adminui`. Run the same locally before tagging:

```bash
make -C core/admin web              # pnpm install + tsc -b + vite build → core/admin/static/dist
cd core/admin/web && pnpm test      # vitest (e.g. lib/scenarios.test.ts, configPersistDiff)
make -C core/admin build            # optional: web + go build -tags adminui
```

Notes:

- **`pnpm run build`** is the real TypeScript gate (`tsc -b` project references + Vite). `pnpm exec tsc --noEmit` alone is not wired the same way.
- **`core/admin/static/dist`** is gitignored; plain `go build` embeds an API-only stub. Release binaries need **`adminui`** after `make web`.
- **New config modules** in `ConfigModuleForm`: each `switch` case must pass **`onDocChange`**, not bare `onChange` — the latter is undefined in `ConfigModuleForm` and fails `tsc -b` (e.g. `case 'scenarios'`).
- **`pnpm run lint`** is stricter than the release build (React hooks rules, etc.); lint failures do not block `pnpm build` today.
