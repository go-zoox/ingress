# Error pages

Ingress answers its own errors (routing misses, upstream failures, WAF blocks, maintenance, ...) through a single error-page pipeline, and separates **“not found” (404)** from **“temporarily unavailable” (503)** — both rendered as a full HTML page instead of a bare text line.

## Built-in pages

Every install ships a built-in dark HTML page for **401, 403, 404, 500, 502, 503 and 504**. No configuration is required; pages are used automatically whenever ingress answers the request itself.

## Configuration

```yaml
error_page_expose_details: false # default: false — hide host/path/method/reason

error_pages:
  pages:
    "404":
      type: builtin
      title: Page Not Found
      subtitle: The page you requested does not exist or has moved.
    "401":
      file: ./errors/401.html
    "502":
      type: inline
      body: |
        <!DOCTYPE html>
        <html lang="en"><head><meta charset="utf-8"><title>502</title></head>
        <body><h1>Bad Gateway</h1><p>Upstream is unavailable.</p></body></html>
```

| Field | Meaning |
| --- | --- |
| `type` | `builtin` (default), `file`, or `inline` |
| `title` / `subtitle` | Copy overrides for `type: builtin` |
| `file` | HTML file for `type: file`; relative paths resolve against the config file directory |
| `body` | Literal HTML for `type: inline` |

Only `401`, `403`, `404`, `500`, `502`, `503` and `504` can be customized; any other status fails `ingress validate`.

`error_page_expose_details: true` adds the request host, path, method and the internal failure reason to built-in pages. Leave it **off** on the public internet — the reason may contain upstream service names and resolver errors.

### Content negotiation

Browsers (`Accept: text/html`) always receive the HTML page. API clients that prefer JSON (`Accept: application/json` with no higher-priority `text/html`) receive `{"status":…,"error":…,"message":…}` instead. Both come from the same page definition.

## Status selection for upstream failures

The status tells the client **why** the request failed; it is derived from the failure itself, not from the rule's `host_type`:

| Situation | Status |
| --- | --- |
| No rule matches the `Host` (and no fallback) | **404** |
| The service name does not exist in DNS (NXDOMAIN) | **404** |
| DNS resolution fails temporarily (timeout, SERVFAIL, ...) | **503** |
| Connection refused — upstream host/container down or restarting | **503** |
| Dial or response timeout (`request.timeout`) | **504** |
| Other proxy/transport failure (TLS handshake, malformed response, plugin error) | **502** |
| The origin answered with its own status (e.g. upstream 503) | **passed through unchanged** |

The last row is deliberate: **ingress never rewrites an upstream response**. If the origin has its own maintenance page or error body, that body is what the client receives.

### Retrying once before the response starts

A transport failure that happens **before a single byte reaches the client** is retried once (100 ms later), mirroring nginx's `proxy_next_upstream`. This covers the common flap where a tunnel/load balancer resets the connection while the upstream behind it is still healthy: the browser navigation simply succeeds instead of showing an error page.

Retries are deliberately conservative:

- only **GET / HEAD** requests without a body (idempotent; a POST is never replayed),
- never for protocol upgrades (WebSocket/h2c) — an upgrade response cannot be replayed,
- never for deliberate `proxy.HTTPError` responses, never for timeouts (the client would just wait twice as long),
- never after a response has started, and never when the first attempt already spent more than 5 s.

Retried failures are classified in the access log and metrics, so a flapping upstream is still visible even when the retry rescued the request.

Protocol upgrades fail like any other request until the switch succeeds: a WebSocket/h2c request whose upstream is unreachable gets the mapped error page (**503** for connection refused, **502** otherwise). Error pages are skipped only once the connection has actually been hijacked, and client cancellations (SSE/streaming disconnects) are ignored so they do not pollute the failure counters.

## Access log

Upstream runtime failures that previously produced only a plain-text body now emit a normal access-log line with the mapped status and `upstream_status=<status>` / `upstream_response_length=-1`, so they show up in admin metrics and log filters.

Two extra fields appear only when they carry information:

| Field | Meaning |
| --- | --- |
| `upstream_attempt=<n>` | 1-based attempt that produced the response; present only when a retry happened (`upstream_attempt=2`) |
| `upstream_error=<kind>` | Failure classification: `connection_reset`, `connection_refused`, `broken_pipe`, `eof`, `timeout`, `dns_not_found`, `dns_error`, `tls_handshake`, `upgrade`, `other` |

Process counters are exposed by the admin API (`GET /api/v1/metrics/overview`, object `proxy_upstream`): `upstream_error_total`, `upstream_retry_total`, `upstream_retry_success_total`, and per-kind counters (`upstream_connection_reset_total`, `upstream_timeout_total`, ...). A rising `upstream_error_total` with a high `upstream_retry_success_total` means "the tunnel flaps, the retry covers it" — fix the upstream/LB rather than the ingress.

## Troubleshooting

- **404 for a service that exists** — check the rule's `backend.service.name` (or `host`) resolves from the ingress process: `getent hosts <name>`, and that the request `Host` actually matches the rule (first match wins).
- **503 but the page title is "Service Unavailable"** — the upstream is not accepting connections (container restarting, wrong `backend.service.port`) or DNS resolution failed temporarily.
- **503 with `X-Ingress-Maintenance: 1`** — [maintenance mode](./maintenance.md), not an upstream failure.
- **502 with a TLS error** — the upstream expects HTTPS (`backend.service.protocol: https`) or carries an untrusted certificate.
