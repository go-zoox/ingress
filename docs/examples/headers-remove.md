# Request header removal examples

Sources live under [`examples/headers-remove/`](https://github.com/go-zoox/ingress/tree/master/examples/headers-remove).

`request.headers_remove` deletes request headers on the outbound hop as the very last step before the
request leaves ingress — after `request.headers` is applied and after `go-zoox/proxy` generates
`X-Forwarded-*` / `X-Real-IP`. See the [rewriting guide](../guide/rewriting.md#removing-request-headers)
for the ordering guarantee and the `X-Forwarded-For` + `proxy.trust_proxy` table.

## Strip forwarding headers for an untrusted upstream

Route A removes the generated forwarding headers (`X-Forwarded-For` / `-Proto` / `-Host` / `-Port` /
`-Target`, `X-Real-IP`) and the client-supplied variants (`True-Client-IP`, `Forwarded`). `trust_proxy`
stays at its default: it controls how the headers are generated, not whether client-supplied values
are sanitised.

<<< @/../examples/headers-remove/ingress.yaml{yaml}

Validate and run it against an httpbin-style echo backend:

```bash
ingress validate -c examples/headers-remove/ingress.yaml

# docker run --rm -p 9000:80 kennethreitz/httpbin
ingress run -c examples/headers-remove/ingress.yaml

curl -s -H "Host: untrusted-upstream.example.com" \
  -H "X-Forwarded-For: 198.51.100.7" \
  -H "X-Real-IP: 198.51.100.7" \
  http://127.0.0.1:8080/headers
# echoed headers: no X-Forwarded-* / X-Real-IP / Forwarded / True-Client-IP
```

## Path backends replace the rule backend

Route B configures `headers_remove` at the rule level and repeats it on the `/api` path backend,
because a path-level `backend.service` **replaces** the host-level one instead of merging with it.
The `/public` path has no list, so it forwards the generated forwarding headers like any normal route:

```bash
curl -s -H "Host: app.example.com" http://127.0.0.1:8080/public/headers
# echoed headers: X-Forwarded-Proto / -Host / -Port are present (this path removes nothing)

curl -s -H "Host: app.example.com" \
  -H "X-Forwarded-For: 198.51.100.7" \
  http://127.0.0.1:8080/api/headers
# echoed headers: no X-Forwarded-For (the repeated path-level list applies)
```

Related: [`proxy.trust_proxy`](../guide/configuration.md#proxy-proxy),
[static asset compression](../guide/compression.md) for the `Accept-Encoding` interaction.
