---
layout: home

hero:
  name: Ingress
  text: Reverse Proxy
  tagline: An Easy, Powerful, Flexible Reverse Proxy
  actions:
    - theme: brand
      text: Get Started
      link: /guide/getting-started
    - theme: alt
      text: View on GitHub
      link: https://github.com/go-zoox/ingress

features:
  - icon: 🚀
    title: Easy to Use
    details: Simple configuration with YAML files. Get started in minutes with minimal setup.
  - icon: 🔒
    title: Secure
    details: Built-in authentication support (Basic, Bearer, JWT, OAuth2, OIDC) and SSL/TLS termination.
  - icon: ⚡
    title: High Performance
    details: Efficient routing with caching support (in-memory or Redis) for optimal performance.
  - icon: 🗜️
    title: Static Asset Compression
    details: On-the-fly Brotli / Zstandard / gzip / deflate negotiation for static assets, with cache-aware identity storage and correct Vary / ETag handling.
  - icon: 🎯
    title: Flexible Routing
    details: Support for exact, regex, and wildcard host matching with path-based routing.
  - icon: 🏥
    title: Health Checks
    details: Built-in health check support for both outer and inner service monitoring.
  - icon: 🛠️
    title: Admin Console
    details: Optional embedded UI and API for routes, logs, TLS, cache, and config validate / publish / reload.

---

## Quick Start

Install Ingress:

```bash
go install github.com/go-zoox/ingress@latest
```

Start the server:

```bash
# Start with default configuration (port 8080)
ingress run

# Start with custom configuration file
ingress run -c ingress.yaml
```

Basic configuration example:

```yaml
version: v1
port: 8080

rules:
  - host: example.com
    backend:
      service:
        name: backend-service
        port: 8080
```

Same routing outcome **without** `backend.type`, or **with** `type: service` — runnable comparisons live in **`examples/basic/ingress.yaml`**.

`backend.type` is optional: Ingress infers **`service`**, **`handler`**, or **`redirect`** when exactly one of those blocks is configured.

For more details, see the [Getting Started Guide](/guide/getting-started).
