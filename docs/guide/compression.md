# Static asset compression

Ingress can compress static responses on the fly, picking the best encoding the client offered:
**Brotli (`br`)**, **Zstandard (`zstd`)**, **gzip** or **deflate**. The feature is **off by default**
and is meant for **static-asset traffic only** — service-proxied upstreams and `file_server`
handler backends — never for dynamic handlers.

It is a *response* feature: the request keeps its usual routing, auth, WAF and cache behavior; the
compressor decides at the end of the chain whether the response may be compressed and how.

## Configuration

```yaml
compression:
  enabled: true
  algorithms: [br, zstd, gzip, deflate]
  levels: { br: 4, zstd: 3, gzip: 5, deflate: 5 }
  min_size: 1024
  max_size: 0
  static_extensions: ['.html', '.htm', '.css', '.js', '.mjs', '.json', '.map', '.svg', '.txt', '.xml', '.wasm', '.webmanifest']
  mime_types: []
  exclude_paths: []
  upstream_accept_encoding: passthrough
```

The block can be set globally, on a rule, and on a path backend:

- global `compression:` — baseline for every route;
- `rules[].compression` — overrides for that host;
- `rules[].paths[].compression` — overrides for that path backend.

Merge order is **global → rule → path**: each layer only overrides the fields it sets explicitly, so a
two-line block such as `compression: { min_size: 0 }` keeps every other inherited value. A local
`enabled: false` turns compression off for that scope without repeating the whole block. Slice fields
have per-field semantics: `levels` merges key by key, `exclude_paths` entries are **appended** to the
inherited list (so a lower layer's exclusions always stay in effect), while `algorithms`,
`static_extensions` and `mime_types` replace the inherited list when set.

## Fields

| Field | Type | Default | Description |
| --- | --- | --- | --- |
| `enabled` | bool | `false` | Master switch. A missing block means the feature is off; where several layers exist, the most specific explicit value wins. |
| `algorithms` | list | `[br, zstd, gzip, deflate]` | Encodings the server is allowed to produce, **in server preference order**. Only used as a tie-break: the client `q` value always wins. |
| `levels` | map | `{br: 4, zstd: 3, gzip: 5, deflate: 5}` | Compression level per algorithm. `br` 0–11, `gzip`/`deflate` 1–9, `zstd` 1–22 (mapped to four internal presets). A local `levels` map merges key by key with the inherited one. |
| `min_size` | int | `1024` | Do not compress when the **known** upstream `Content-Length` is smaller than this. `0` means no lower bound. |
| `max_size` | int | `0` | Do not compress when the known `Content-Length` is larger than this. `0` means unlimited; a non-zero value must be ≥ `min_size`. |
| `static_extensions` | list | `.html .htm .css .js .mjs .json .map .svg .txt .xml .wasm .webmanifest` | Static-asset suffix allowlist. For service-proxied requests the **request path** suffix is checked; for `file_server` the **served file** extension is checked instead (so `/` serving `index.html` can be compressed). Omit the field to keep the defaults; an explicit `[]` means **no extension filter** (the MIME and other response gates still apply). |
| `mime_types` | list | `[]` | Extra `Content-Type` values that may be compressed, on top of the built-in compressible list. The built-in blacklist / already-compressed types (images, fonts such as `woff2`, zip, pdf, `application/octet-stream`, …) are always skipped. |
| `exclude_paths` | list | `[]` | Ordered path exclusion list, first match wins. Entries are either scalars or `{match, match_type}`; `match_type` is `auto` / `exact` / `prefix` / `regexp`, `auto` infers the same way as `auth.exclude_paths` (regexp metacharacters → regexp, trailing `/` or `*` → prefix, otherwise exact). Scalar entries are normalized to `{match: …}` when the config file is loaded; local entries are appended to inherited ones. |
| `upstream_accept_encoding` | string | `passthrough` | What to send upstream on the **request**: `passthrough` forwards the client `Accept-Encoding` untouched; `prefer_identity` sends `identity` for requests that match the static-asset policy. |

## Request and response gates

Compression runs only when **all** of the request checks pass:

- method is **`GET`** — `HEAD` is never compressed;
- not a `Range` request (`file_server` included);
- static-asset suffix matches `static_extensions` (unless the list is explicitly empty): the request path for service proxies, the served file extension for `file_server`;
- request path does **not** match an entry in `exclude_paths`.

And **all** of the response checks pass:

- status is **`200`**;
- upstream did not already send a `Content-Encoding` (empty or `identity` counts as uncompressed);
- `Content-Type` is compressible — the built-in allowlist (most `text/*` except `text/event-stream`,
  JavaScript, JSON, XML, SVG, `application/wasm`, …) plus `mime_types`, minus the built-in
  blacklist and already-compressed types;
- no `Cache-Control: no-transform`;
- not a `Range` request, and not `206` / `304` / `204` / `101` / SSE;
- the known `Content-Length` is within `[min_size, max_size]`. Size limits only apply when upstream
  sent a length; chunked responses are gated by the other checks.

## Negotiation and priority

The response encoding is negotiated from the request `Accept-Encoding` against the configured
`algorithms`. Client `q` values decide first; the order in `algorithms` only breaks ties between
codings with the same `q`. For example, with the default order `[br, zstd, gzip]`, a client sending
`Accept-Encoding: gzip;q=1.0, br;q=0.8` receives **gzip**, because the client prefers it.

Codings that are not enabled in `algorithms` are ignored. When the client offers nothing usable the
response is sent as **identity** — v1 never answers `406 Not Acceptable`.

## Upstream already compressed (passthrough vs `prefer_identity`)

If the upstream response already carries a `Content-Encoding`, ingress **passes it through
byte-for-byte and never compresses again** — the same rule protects pre-compressed files and
upstreams that compress themselves.

The default `upstream_accept_encoding: passthrough` keeps the client `Accept-Encoding` on the
request, so the upstream still sees every encoding the client supports. That saves CPU on both
sides when the upstream already compresses with gzip, **but** it means `br` / `zstd` are only
reachable when the upstream returns an identity body. If you want ingress to always pick the best
encoding, use `prefer_identity`: for requests that match the static-asset policy it sends
`Accept-Encoding: identity` upstream, receives identity bytes, and compresses them itself.

| | `passthrough` (default) | `prefer_identity` |
| --- | --- | --- |
| Upstream request | client `Accept-Encoding` unchanged | `identity` for matching static requests |
| Upstream already compresses | passes the compressed body through, no recompression | upstream asked for identity, ingress compresses |
| `br` / `zstd` from ingress | only when the upstream returns identity | always available |
| Extra CPU | lower (compressed bodies pass through) | higher (ingress compresses every hit) |
| Pre-compressed files on disk | served as-is | still served as-is (encoding already present) |

v1 does not transcode: if the upstream chose an encoding the client did not offer, the response is
still passed through (the decode-and-recompress path is out of scope for v1).

## Compression response headers

When a response is compressed by ingress:

- `Content-Encoding` is set to the chosen coding;
- `Content-Length` is replaced with the encoded length when it can be computed: `file_server` and
  response-cache hits always can, and proxied bodies whose upstream length is known and at most
  **1 MiB** are buffered for the same purpose; larger or unknown-length bodies drop `Content-Length`
  and are streamed with **chunked** transfer encoding;
- `Vary: Accept-Encoding` is appended (or created), so downstream caches keep encodings apart;
- a strong `ETag` is weakened to `W/…` (the byte representation changed);
- `Content-MD5` is removed (the payload hash is no longer valid).

`gzip` is the RFC 1952 format; `deflate` is the **zlib** format (RFC 1950), not raw deflate.

## Interaction with the HTTP response cache (`backend.cache`)

The response cache always stores the **identity** body and compresses on the way out:

- a cache hit is compressed on the fly for each client, from the same identity entry;
- if the cached entry itself is an upstream-compressed body, it is only used for a client that
  accepts that coding; otherwise the request goes back to the origin.

The risky combination is the default `passthrough` plus an upstream that compresses **without**
sending `Vary: Accept-Encoding`: cache entries and downstream caches cannot tell which encoding a
stored body is. Use `prefer_identity` in that scenario — or, on the cache side, `backend.cache`
`skip_vary` to avoid Vary-driven skips. See the [response cache guide](/guide/caching) for the cache
fields themselves.

## Access log

When a request matches the compression policy (route enabled, `GET`, static gate passed), access log
lines carry a `compress=` field; requests that never enter the policy (non-static paths, non-`GET`)
omit the field entirely:

```text
203.0.113.44 app.example.com -> app.internal:8080 "GET /assets/app.css HTTP/1.1" 200 8ms cache_hit=0 waf_block=0 ban_block=0 rate_limit_block=0 maintenance_block=0 real_ip=203.0.113.44 referer=- ua=curl/8.0 xff=- tls_protocol=- tls_cipher=- upstream_status=200 upstream_response_length=1024 upstream_response_time=8ms compress=br
```

| Value | Meaning |
| --- | --- |
| `br` / `zstd` / `gzip` / `deflate` | ingress compressed the response with that coding |
| `upstream` | upstream response was already compressed and passed through |
| `off` | the request matched the compression policy but the response was not compressed (skipped by a response gate) |

## Limits

- **No transcoding** in v1: a client that does not accept the upstream encoding still receives it.
- **No `HEAD` compression**: HEAD responses are passed through unchanged.
- **No dynamic handler compression**: templates / `script` handlers are left alone; only service
  upstreams and `file_server` responses participate.
- **No `406`**: unsupported `Accept-Encoding` falls back to identity.
- **No partial compression**: `Range` requests and `206` responses are skipped.

## Troubleshooting

1. **No `Content-Encoding` at all.** Check, in order: `compression.enabled: true` reaches the
   matched route; the method is `GET`; the path suffix is allowed and not excluded; the upstream
   did not already send `Content-Encoding`; the status is `200`; the `Content-Type` is compressible
   (inspect it with `curl -s -D - -o /dev/null -H 'Accept-Encoding: gzip' <url>` — plain `curl -sI`
   sends `HEAD`, which is never compressed, so it cannot show `Content-Encoding`); the body is not
   below `min_size`; no `Cache-Control: no-transform`; not a `Range` request.
2. **`gzip` although `br` was offered.** The upstream compressed first and the default
   `passthrough` mode forwarded it. Switch to `prefer_identity` if you want ingress to choose.
3. **Response is compressed twice or shows garbage.** Check the upstream/proxy chain: a second
   compressor must not touch responses that already carry `Content-Encoding`; ingress itself never
   double-compresses.
4. **A shared cache serves the wrong encoding.** If `passthrough` is combined with an
   upstream-compressed body and no `Vary`, switch to `prefer_identity` (identity bodies in the
   cache, per-client compression) or set `skip_vary` on `backend.cache`; see the cache interaction
   section above.
5. **Compression log field says `off`.** The request matched the policy but a response gate rejected
   it — the HTTP status, content type and size gates above are the usual suspects.

## Runnable samples

See [compression examples](/examples/compression) for a global baseline, rule/path overrides and a
`prefer_identity` + cache setup. Related guides: [HTTP response cache](/guide/caching) and
[security response headers](/guide/security-headers).
