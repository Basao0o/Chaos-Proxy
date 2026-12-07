# Chaos Proxy (`chaos-proxy`)

A lightweight, zero-downtime HTTP/HTTPS fault-injection reverse proxy CLI **and native macOS Desktop App** written in Go & React.

`chaos-proxy` sits between your local frontend/backend and external APIs (Stripe, GitHub, internal microservices, etc.) and injects controlled network failures configured via a hot-reloaded YAML file or the visual desktop UI:
- **Latency & Symmetric Jitter** (context-aware, cancels cleanly if client times out)
- **Synthetic HTTP Errors** (`429 Too Many Requests` with `Retry-After`, `500`, `502`, `503`)
- **TCP Connection Aborts** (`http.Hijacker` with raw kernel `TCP RST` or `mid_stream` payload truncation)
- **JSON Response Tampering** (static mock `replace` or live upstream deep-merge `patch`, including `gzip`-compressed responses and Before/After JSON diff inspection)
- **Native macOS Desktop Console (~7.8 MB)** (`AppKit` + `WKWebView` + Menu Bar item + embedded React SSE dashboard, 1-click network profiles, visual rule builder, and request replay)
- **Lock-Free YAML Hot-Reload** (`sync/atomic.Pointer` + directory-level `fsnotify` debouncing)

---

## Architecture

```text
  Frontend / Service
          │
          ▼  HTTP Request (localhost:8080)
┌───────────────────────────────────────────────────────────┐
│                      chaos-proxy                          │
│                                                           │
│  ┌─────────────────────┐    atomic.Pointer[Config]        │
│  │  fsnotify Watcher   │ ──────────────────────────┐      │
│  └─────────────────────┘                           ▼      │
│                                           ┌─────────────┐ │
│  SSE /__chaos/events ──► React Desktop UI │Rule Matcher │ │
│                                           └──────┬──────┘ │
│                                                  │        │
│       ┌───────────────────┬──────────────────┬───┴────┐   │
│       ▼                   ▼                  ▼        ▼   │
│  Latency+Jitter    HTTP 429/5xx       TCP Hijack   Reverse│
│  (ctx-aware)      (short-circuit)   (RST / Mid)    Proxy  │
│                                                       │   │
│                                        ModifyResponse │   │
│                                        (JSON Patch)   │   │
└───────────────────────────────────────────────────────┼───┘
                                                        ▼
                                            External Upstream API
```

---

## Quick Start

### Option A: Native macOS Desktop App
```bash
# Package and launch dist/Chaos Proxy.app
make open-app

# Or launch the native desktop window directly from terminal
make desktop
```

### Option B: Headless CLI Mode
```bash
make build
./bin/chaos-proxy init -o chaos.yaml
./bin/chaos-proxy validate -c configs/chaos.example.yaml
./bin/chaos-proxy run -c configs/chaos.example.yaml
```

### 4. Send test requests in another terminal
```bash
# Latency + jitter (75% probability)
curl -i http://localhost:8080/users/1

# Forced HTTP 503 via request header match
curl -i -H "X-Chaos-Force: 503" http://localhost:8080/users/1

# Rate limit simulation (POST -> 429 + Retry-After)
curl -i -X POST http://localhost:8080/posts -d '{"title":"hello"}'

# Live upstream JSON field mutation
curl -s http://localhost:8080/todos/1

# Inspect real-time atomic metrics
curl -s http://localhost:8080/__chaos/stats
```

---

## Configuration Reference (`chaos.yaml`)

```yaml
version: "1"

proxy:
  listen: ":8080"
  target: "https://jsonplaceholder.typicode.com"
  timeout: 15s

rules:
  - name: "slow-users"
    match:
      methods: ["GET"]
      path_prefix: "/users"
    probability: 0.75
    faults:
      latency:
        delay: 1200ms
        jitter: 400ms # uniform in [800ms, 1600ms]

  - name: "rate-limit-posts"
    match:
      methods: ["POST"]
      path: "/posts"
    probability: 0.50
    faults:
      latency:
        delay: 250ms
      status:
        code: 429
        headers:
          Retry-After: "5"
        body: '{"error": "rate_limit_exceeded"}'

  - name: "drop-comments-tcp"
    match:
      methods: ["GET"]
      path_regex: "^/posts/[0-9]+/comments$"
    probability: 0.35
    faults:
      abort:
        mode: "tcp_rst" # "tcp_rst" (ECONNRESET) or "mid_stream" (truncated HTTP 200 body)

  - name: "tamper-todo-json"
    match:
      methods: ["GET"]
      path_prefix: "/todos/"
    probability: 1.0
    faults:
      json_override:
        mode: "patch" # "patch" (deep-merges real upstream JSON) or "replace" (static mock)
        patch:
          completed: true
          title: "[CHAOS INJECTED] Mutated title"
```

---

## Engineering Highlights

- **Zero-Lock Request Hot Path**: Active rules are stored behind `sync/atomic.Pointer[config.Config]`, and probability sampling uses Go's per-thread lock-free `math/rand/v2`.
- **Editor-Safe Hot Reloading**: Watches the parent directory with `fsnotify` + debouncing so atomic file saves (`write temp -> rename`, used by Vim, JetBrains, and VS Code) never break the inode watch. Invalid YAML reloads are rejected gracefully while preserving the previous working snapshot.
- **Authentic Socket Failures**: Uses `http.Hijacker` with `SetLinger(0)` to emit genuine kernel `TCP RST` packets (`ECONNRESET`), or flushes partial HTTP 200 payloads before closing to trigger client `io.ErrUnexpectedEOF`.
- **Race-Verified**: Covered by unit and end-to-end `httptest` suites running under `go test -race`.

```bash
make race
```

## License

This project is licensed under the [MIT License](LICENSE).
