# IP allowlist examples

Sources live under [`examples/ip-allowlist/`](https://github.com/go-zoox/ingress/tree/master/examples/ip-allowlist).

## Internal + specific IPs per host

<<< @/../examples/ip-allowlist/ingress.yaml

## Behind a load balancer (`trusted_proxies`)

<<< @/../examples/ip-allowlist/trusted-proxy.yaml

## Allow with a denied exception

<<< @/../examples/ip-allowlist/deny-and-allow.yaml

## Exact single IP

<<< @/../examples/ip-allowlist/single-ip.yaml

## Public paths inside a protected host (`allow_bypass_paths`)

Non-allowlisted clients may reach health checks, callbacks and public assets while every other path still requires an allow entry. `deny`, WAF signatures, rate limits and bans keep applying.

<<< @/../examples/ip-allowlist/allow-bypass-paths.yaml

## Validate

```bash
ingress validate -c examples/ip-allowlist/ingress.yaml
```

See [WAF guide](../guide/waf.md#route-level-ip-allowlist-per-host) for semantics.
