# Reverse Proxy Configuration — Single-Listener Gateway

## Architecture (ADR-044)

The Omnipus gateway serves everything on **one** TCP listener: `gateway.port` (default **5000**). That listener carries:

- the embedded SPA (`GET /`, static assets),
- the authenticated REST/WebSocket/SSE API (`/api/v1/*`),
- and agent-generated dev/static previews at `/preview/<agent>/<token>/…` — the surface produced by the unified `serve_web` tool.

There is **no separate preview port**: shared previews use `/preview/<agent>/<token>/` on the configured browser-facing address. When that configured address is `http://localhost`, the serving tool can also return a per-preview `http://<random-name>.localhost[:port]/` address on the same listener. One listener does not mean one browser origin. The config keys that used to configure a second listener — `gateway.preview_port`, `preview_host`, `preview_origin`, `preview_listener_enabled` — were **deleted with no back-compat**; a `config.json` still carrying them has those keys silently ignored (the fields no longer exist on `GatewayConfig`).

`/preview/` is registered bare on the main mux — no `withAuth`/session wrapping, because the URL path token *is* the credential. The preview prefix is one of several exemptions from the cross-site request-forgery (CSRF) check, alongside the webhook, Library-preview and Mail-preview prefixes (`middleware.PreviewPathPrefix` and the default exempt prefixes in the CSRF middleware). Other routes have their own authentication and request-check requirements; the listener is not uniformly session-authenticated (the app shell, for example, is served without a session).

**Preview is a link, not an iframe.** The SPA never embeds preview content in an `<iframe>`; it renders a clickable link that opens in the user's own browser tab (or the agent's built-in browser live panel). There is no "two-port origin isolation" model to reason about here — that design was superseded by ADR-044. The operative security boundary is now the HttpOnly session cookie (unreadable by JS, including any JS the previewed app serves), CSP `frame-ancestors`, and the reserved-cookie-stripping the proxy applies to previewed-app responses — not port separation.

`gateway.preview_enabled` (default `true`) is a **live** toggle: read fresh on every request, no restart required. Flipping it to `false` 404s `/preview/` and makes `serve_web` refuse immediately; it does not tear down already-running dev servers (those idle-TTL out on their own).

---

## Default deployment (no proxy, bare IP)

When running on a VPS without TLS termination, expose the one port in the firewall:

```bash
ufw allow 5000/tcp
```

The gateway binds `gateway.port` on the host specified by `gateway.host`. The default host is `127.0.0.1`, so opening the firewall alone does not make it reachable: for remote access, set `gateway.host` to an address clients can reach (for example `0.0.0.0`) and set `gateway.public_url` to the complete address the browser uses, such as `http://<reachable-ip>:5000`. A wildcard bind without a public URL cannot mint preview links. Restart the gateway after changing either setting.

---

## nginx (single server block)

```nginx
# /etc/nginx/sites-available/omnipus

server {
    listen 443 ssl http2;
    server_name omnipus.example.com;

    ssl_certificate     /etc/letsencrypt/live/omnipus.example.com/fullchain.pem;
    ssl_certificate_key /etc/letsencrypt/live/omnipus.example.com/privkey.pem;

    # SSE and streaming (chat) and previews of arbitrary size — disable
    # buffering so events/bytes reach the client immediately.
    proxy_buffering off;
    proxy_read_timeout 3600s;

    location / {
        proxy_pass http://127.0.0.1:5000;

        # Forward the real Host and client info — the gateway's CORS/CSP/WS
        # origin checks and audit logging depend on these being accurate.
        proxy_set_header Host              $host;
        proxy_set_header X-Forwarded-For   $proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto $scheme;
        proxy_set_header X-Real-IP         $remote_addr;

        # WebSocket upgrade — used by the chat stream AND by the built-in
        # browser live panel's WS frames. Both share this one listener now.
        proxy_http_version 1.1;
        proxy_set_header Upgrade    $http_upgrade;
        proxy_set_header Connection "upgrade";
    }
}

# Redirect plain HTTP → HTTPS
server {
    listen 80;
    server_name omnipus.example.com;
    return 301 https://$host$request_uri;
}
```

Obtain the certificate with `certbot certonly --nginx -d omnipus.example.com` (a single hostname — there is no preview subdomain to cover).

Enable and reload:

```bash
ln -s /etc/nginx/sites-available/omnipus /etc/nginx/sites-enabled/
nginx -t && systemctl reload nginx
```

Package exports and imports run one at a time: while one export is being built or one uploaded package is being checked, the next one waits on its open connection without an answer. A long wait (a large package ahead of it) can reach the proxy's own time limit for an upload or a download (`proxy_read_timeout` above, or your proxy's equivalent) and end the request at the proxy. If that happens, try again when the other export or import has finished, or raise the limit.

---

## Caddy alternative

Caddy handles TLS automatically via its built-in ACME client.

```caddyfile
# /etc/caddy/Caddyfile

omnipus.example.com {
    reverse_proxy 127.0.0.1:5000 {
        header_up Host              {host}
        header_up X-Forwarded-For   {remote_host}
        header_up X-Forwarded-Proto {scheme}
        flush_interval -1
    }
}
```

`flush_interval -1` disables buffering (equivalent to nginx's `proxy_buffering off`) and covers both the SSE/chat stream and previews. Caddy's `reverse_proxy` upgrades WebSocket connections automatically — no extra directive needed.

Reload:

```bash
caddy reload --config /etc/caddy/Caddyfile
```

---

## Operator config

With either proxy, the gateway must know the fully-qualified HTTPS origin the browser actually reaches, so it can set correct `Content-Security-Policy` / CORS headers, validate the WebSocket `Origin` on upgrade, and mint absolute `/preview/…` URLs that resolve. Set this in `~/.omnipus/config.json`:

```json
{
  "gateway": {
    "host": "127.0.0.1",
    "port": 5000,
    "public_url": "https://omnipus.example.com"
  }
}
```

| Field | Purpose |
|---|---|
| `host` | The interface the gateway binds. The default is `127.0.0.1`, which is correct when a reverse proxy on the same machine handles external traffic; use `0.0.0.0` (together with `public_url`) for bare-IP deployments. |
| `public_url` | The complete browser-facing origin, normally HTTPS behind a reverse proxy. It is used when constructing preview URLs and configuring request checks. Restart the gateway after changing it so these consumers agree: the `serve_web` tool reads current configuration, while some existing REST and WebSocket checks retain the address captured at startup. A configuration reload alone does not update all of them. Do not rely on a missing or mismatched public address to reject every request; some checks also accept a matching request Host. A wildcard bind with no public address cannot mint preview links. |

### Accurate client-IP audit logging (`gateway.trust_xff`)

By default, the gateway reads the client IP from `r.RemoteAddr` exclusively. This prevents clients from spoofing their audit-log IP on bare-IP / single-binary deployments (where there is no trusted intermediary to set `X-Forwarded-For`).

When a trusted reverse proxy (nginx, Caddy, etc.) sits in front, set:

```json
{
  "gateway": {
    "trust_xff": true
  }
}
```

With `trust_xff: true` the gateway uses the rightmost forwarded address for the audit `remote_ip` field and for IP-keyed rate limits, including login and provider sign-in limits, which gives the real client IP rather than the proxy's loopback address. Other limits, such as account/workspace knowledge-query budgets, use different keys.

**Which entry is used: the rightmost one.** `X-Forwarded-For` is a list, and only its last entry is written by the proxy the gateway trusts — every entry to the left of it was supplied by whatever sent the request. The nginx line above uses `$proxy_add_x_forwarded_for`, which *appends* the connecting peer to whatever the client already sent: a client that sends `X-Forwarded-For: 6.6.6.6` arrives at the gateway as `6.6.6.6, <its real address>`. Reading the leftmost entry would therefore read a value the client chose, letting it forge its audit IP and get a fresh rate-limit bucket on every request. The gateway reads the **rightmost** entry instead. Caddy's `header_up X-Forwarded-For {remote_host}` *replaces* the header with the peer address, so its single entry is both leftmost and rightmost — that configuration is unaffected either way.

**Multi-hop chains (e.g. a CDN in front of nginx) are not supported by this flag.** The rightmost entry is the innermost proxy's view, so with a CDN in front you will see the CDN edge address, not the origin client. This is deliberate: the gateway never prefers a value it cannot trust over one it can. If you need true client IPs behind a chain, terminate it at a single proxy you control (so the gateway's peer *is* the client's last untrusted hop), or leave `trust_xff` off.

**Security note:** Only enable `trust_xff` when all traffic to the gateway port passes through your controlled proxy. If any external client can reach the gateway port directly, they can connect without going through the proxy at all and supply a fully-forged `X-Forwarded-For` header — the rightmost-entry rule protects against a client *behind* your proxy, not against one that bypasses it.

### Loopback-gated endpoints behind a same-host proxy (added 2026-07-18)

Behind a same-host reverse proxy, every request the gateway sees presents a loopback
`RemoteAddr` (the proxy's own connection to the gateway, not the original client). This
means the live-browser capture-ingest endpoint's loopback-address gate (IPv4 and IPv6 loopback, by
design — see ADR-047 D6) provides **no additional defense** in that topology: any
request reaching the proxy on that path also reaches the gateway looking like
loopback. This is expected and accounted for — the **per-stream capability token**
(minted by the gateway, injected out-of-band via CDP, never in a URL) is the sole
security boundary for that endpoint, not the loopback check. The same same-host-proxy
caveat applies to any other loopback-only gate; see `gateway.trust_xff` above for the
analogous IP-spoofing consideration on the **login rate limiter**, which keys off the
same `RemoteAddr`/`X-Forwarded-For` resolution.

---

## Disabling previews (`gateway.preview_enabled`)

Previews (`/preview/` and `serve_web`) can be turned off entirely without touching the reverse proxy or restarting the process:

```json
{
  "gateway": {
    "preview_enabled": false
  }
}
```

This is read **live** on every request — no restart, and no reverse-proxy config change needed either way, since `/preview/` was never a separate listener to disable. Setting it `false` 404s every `/preview/…` request immediately (existing chat cards may still display their earlier links, but those links return an error while previews are disabled) and makes `serve_web` refuse new registrations with a clear error; it does not kill any dev server already running (those idle-TTL out on their own). Flipping it back to `true` re-enables the surface on the very next request.

---

## Local development (no proxy, no TLS)

For local development the single port works out of the box without any configuration:

| Setting | Default |
|---|---|
| `gateway.host` | `127.0.0.1` |
| `gateway.port` | `5000` |
| `gateway.public_url` | *(unset — falls back to a `host:port` heuristic; fine for `localhost`)* |

Open `http://localhost:5000` in the browser. Chat, the API and shared preview links resolve on that same listener — no second port to reach. Opening Omnipus as `localhost` does not by itself change preview-address selection: the configured address decides whether isolated localhost links are also returned. For example, setting `gateway.public_url` to `http://localhost:5000` makes the installation eligible for both forms; adjust the port to your configuration.
