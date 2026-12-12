# Compression examples

Sources live under [`examples/compression/`](https://github.com/go-zoox/ingress/tree/master/examples/compression).

Static-asset compression is **off by default**; these files show the three usual setups: a global
baseline, per-rule / per-path overrides, and `prefer_identity` combined with the response cache.

## Global baseline

Enable compression once and let every route use the defaults: `br` / `zstd` / `gzip` / `deflate`
negotiated from the client `Accept-Encoding`, 1024-byte lower bound, static extensions allowlist.

<<< @/../examples/compression/basic.yaml{yaml}

Validate:

```bash
ingress validate -c examples/compression/basic.yaml
```

```bash
curl -sI -H "Host: app.example.com" \
  -H "Accept-Encoding: br, gzip" \
  http://127.0.0.1:8080/assets/app.css
# Content-Encoding: br
# Vary: Accept-Encoding
```

## Rule and path overrides

`rules[].compression` disables compression for a whole host (here the admin console), while
`rules[].paths[].compression` overrides single fields for one path backend — `min_size: 0` for tiny
assets and a narrower algorithm list, `enabled: false` for already-compressed downloads. The
rule-level `exclude_paths` uses the scalar shorthand and is normalized to `{match: …}` at config
load time.

<<< @/../examples/compression/overrides.yaml{yaml}

Validate:

```bash
ingress validate -c examples/compression/overrides.yaml
```

```bash
# compressed even under the 1024-byte default min_size
curl -sI -H "Host: www.example.com" -H "Accept-Encoding: br" \
  http://127.0.0.1:8080/assets/tiny-icon.svg
# excluded -> no Content-Encoding
curl -sI -H "Host: www.example.com" -H "Accept-Encoding: br" \
  http://127.0.0.1:8080/assets/vendor/lib.js
# whole rule disabled -> no Content-Encoding
curl -sI -H "Host: admin.example.com" -H "Accept-Encoding: br" \
  http://127.0.0.1:8080/
```

## `prefer_identity` with the response cache

`passthrough` (the default) forwards the client `Accept-Encoding` upstream, so an upstream gzip body
is passed through and `br` / `zstd` are only reachable when the upstream returns identity.
`prefer_identity` asks the upstream for identity and lets ingress pick the best encoding; paired with
`backend.cache`, the identity body is stored once and compressed per client on the way out.

<<< @/../examples/compression/prefer-identity.yaml{yaml}

Validate:

```bash
ingress validate -c examples/compression/prefer-identity.yaml
```

```bash
curl -sI -H "Host: static.example.com" \
  -H "Accept-Encoding: zstd, br, gzip" \
  http://127.0.0.1:8080/static/main.js
# Content-Encoding: zstd
# Vary: Accept-Encoding
# access log: cache_hit=1 compress=zstd (second request)
```

See the [compression guide](../guide/compression.md) for the full field table, negotiation rules,
header behavior and limits. Related: [HTTP response cache](../guide/caching.md).
