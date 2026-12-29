# Go Execution Engine

[![Go Version](https://img.shields.io/badge/Go-1.23+-00ADD8?logo=go)](https://golang.org)
[![Docker](https://img.shields.io/badge/Docker-required-2496ED?logo=docker)](https://docker.com)
[![License](https://img.shields.io/badge/License-MIT-green.svg)](LICENSE)
[![Build Status](https://img.shields.io/badge/build-passing-brightgreen)](https://github.com/varadisthedev/go-execution-engine/actions)
[![Contributions Welcome](https://img.shields.io/badge/contributions-welcome-orange.svg)](CONTRIBUTING.md)

A high-performance, secure code execution engine for online judges, learning platforms, and competitive programming systems. Built with Go and Docker, designed for **safety**, **speed**, and **scalability**.

## Overview

The Go Execution Engine accepts code execution requests via HTTP, compiles and runs them in isolated Docker sandboxes, and returns structured results. It powers code evaluation pipelines for learning platforms.

```mermaid
flowchart TB
    subgraph Client["🎯 Client (LMS / Visualizer / Harness)"]
        direction TB
        API[POST /execute]
        Health[GET /health]
    end

    subgraph Engine["⚡ Execution Engine (Go)"]
        direction TB
        Router[HTTP Router]
        Auth[API Key Auth]
        Queue[Concurrency Queue]
        Executor[Engine Core]
        Cache[Compilation Cache]
    end

    subgraph Sandbox["🐳 Docker Sandbox (Runner)"]
        direction TB
        Container[(Container)]
        Compile[Compile Step]
        Run[Run Step]
        Artifacts[Artifact Collection]
    end

    Client -->|Request| Router
    Router --> Auth
    Auth --> Queue
    Queue --> Executor
    Executor -->|Cache Hit?| Cache
    Cache -->|Miss| Sandbox
    Executor -->|Cache Miss| Sandbox
    Sandbox --> Container
    Container --> Compile
    Compile --> Run
    Run --> Artifacts
    Artifacts -->|Result| Executor
    Executor -->|Response| Client
```

## Features

| Feature | Description |
|---------|-------------|
| **Multi-language Support** | C, C++, Java, Python, JavaScript |
| **Secure Sandboxing** | Docker containers with `--read-only`, `--cap-drop=ALL`, no network, user namespace isolation |
| **Compilation Caching** | SHA256-keyed LRU cache with TTL and size limits |
| **Batch Execution** | Ordered batch runs with per-case timeouts and budget enforcement |
| **Concurrency Control** | Token bucket queue with configurable limits and 503 backpressure |
| **Observability** | Health endpoints, execution metrics, toolchain reporting |
| **Replay Tool** | Built-in benchmarking against baseline engines |

## Architecture

```mermaid
sequenceDiagram
    participant Client
    participant API as HTTP API
    participant Queue
    participant Engine
    participant Cache
    participant Docker as Docker Sandbox

    Client->>API: POST /execute {language, sourceCode, stdins[]}
    API->>API: Validate API Key
    API->>Queue: Acquire slot (max concurrent)
    alt Queue Full
        Queue-->>Client: 503 Service Unavailable
    else Slot Acquired
        Queue->>Engine: Execute(request)
        Engine->>Cache: Check compilation cache
        alt Cache Hit
            Cache-->>Engine: Return artifacts
        else Cache Miss
            Engine->>Docker: Create container
            Docker->>Docker: Compile (if needed)
            Docker->>Docker: Run with stdin
            Docker-->>Engine: {stdout, stderr, exitCode, timedOut, artifacts}
            Engine->>Cache: Store artifacts
        end
        Engine-->>API: Response
        Queue->>Queue: Release slot
        API-->>Client: JSON Result
    end
```

## Quick Start

### Prerequisites

- **Go 1.23+**
- **Docker** (Linux container mode)
- **Linux** or **WSL2** (required for runner container)

### Local Development

```powershell
# 1. Build the sandbox image
docker build -t go-executor:local .

# 2. Set required environment variable
$env:EXECUTION_SERVICE_API_KEY = "local-development-key"

# 3. Start the engine
go run ./cmd/executor
```

### Test an Execution

```powershell
$headers = @{ "X-Internal-Api-Key" = $env:EXECUTION_SERVICE_API_KEY }
$body = '{
  "language": "python",
  "sourceCode": "print(int(input()) * 2)",
  "stdins": ["4\n", "7\n"],
  "timeoutMs": 5000
}'
Invoke-RestMethod http://127.0.0.1:3000/execute -Method Post -Headers $headers -ContentType application/json -Body $body
```

**Response:**
```json
{
  "results": [
    {"stdout": "8\n", "stderr": "", "exitCode": 0, "timedOut": false, "runtimeMs": 45, "cacheHit": false},
    {"stdout": "14\n", "stderr": "", "exitCode": 0, "timedOut": false, "runtimeMs": 38, "cacheHit": true}
  ]
}
```

## AWS deployment

See the [EC2 deployment setup](deploy/README.md) for the GitHub variables and AWS permissions.

## API Reference

The engine serves a welcome page at `/`, read-only Swagger UI at `/docs`,
and the OpenAPI document at `/openapi.json`. Swagger UI loads pinned assets
from jsDelivr. These routes are available wherever the engine is reachable.
`/execute` and `/health/details` require the internal API key.


### POST `/execute`

Authenticated endpoint for code execution.

**Headers:**
| Header | Required | Description |
|--------|----------|-------------|
| `X-Internal-Api-Key` | Yes | Shared secret for authentication |
| `Content-Type` | Yes | `application/json` |

**Request Body:**
```json
{
  "language": "python",
  "sourceCode": "print(int(input()) * 2)",
  "stdin": "4\n",
  "stdins": ["4\n", "7\n"],
  "timeoutMs": 5000
}
```

| Field | Type | Required | Description |
|-------|------|----------|-------------|
| `language` | string | Yes | One of: `c`, `cpp`, `java`, `python`, `javascript` |
| `sourceCode` | string | Yes | Source code to execute |
| `stdin` | string | No* | Single input (mutually exclusive with `stdins`) |
| `stdins` | string[] | No* | Batch inputs (1-50 entries) |
| `timeoutMs` | number | No | Per-case timeout (1-15000ms, default: 5000) |

**Response (Single):**
```json
{
  "stdout": "8\n",
  "stderr": "",
  "exitCode": 0,
  "timedOut": false,
  "runtimeMs": 45,
  "compileError": "",
  "cacheHit": false
}
```

**Response (Batch):**
```json
{
  "results": [
    {"stdout": "8\n", "stderr": "", "exitCode": 0, "timedOut": false, "runtimeMs": 45, "cacheHit": false},
    {"stdout": "14\n", "stderr": "", "exitCode": 0, "timedOut": false, "runtimeMs": 38, "cacheHit": true}
  ]
}
```

### GET `/health`

Public liveness probe.

**Response:**
```json
{
  "status": "ok",
  "service": "execution-service",
  "version": "0.1.0",
  "timestamp": "2024-01-15T10:30:00Z",
  "goVersion": "go1.23.1",
  "uptime": 3600.5
}
```

### GET `/health/details`

Authenticated readiness probe with diagnostics.

**Response:**
```json
{
  "status": "ok",
  "toolchains": {
    "gcc": {"available": true, "version": "gcc (Debian 13.2.0) 13.2.0"},
    "g++": {"available": true, "version": "g++ (Debian 13.2.0) 13.2.0"},
    "javac": {"available": true, "version": "javac 17.0.9"},
    "java": {"available": true, "version": "openjdk 17.0.9"},
    "python3": {"available": true, "version": "Python 3.11.6"},
    "node": {"available": true, "version": "v20.9.0"}
  },
  "execution": {
    "active": 2,
    "queued": 0,
    "maxConcurrent": 7,
    "maxQueue": 16,
    "rejected": 0
  },
  "metrics": {
    "admitted": 1234,
    "queueWaitMs": 15
  }
}
```

## Configuration

| Environment Variable | Default | Description |
|---------------------|---------|-------------|
| `EXECUTION_SERVICE_API_KEY` | *required* | Shared secret for API authentication |
| `LISTEN_ADDR` | `127.0.0.1:3000` | HTTP server address |
| `PORT` | `3000` | Port override for `LISTEN_ADDR` |
| `SANDBOX_IMAGE` | `go-executor:local` | Docker image for runner containers |
| `MAX_CONCURRENT_EXECUTIONS` | CPU-1 (min 1) | Max parallel executions |
| `MAX_QUEUE_SIZE` | `16` | Max queued requests (0 = unlimited) |
| `MAX_BATCH_RUNS` | `50` | Max cases per batch request |
| `DEFAULT_TIMEOUT_MS` | `5000` | Default per-case timeout |
| `HARD_MAX_TIMEOUT_MS` | `15000` | Absolute maximum timeout |

## Sandbox Security Model

```mermaid
graph TD
    subgraph Host["🖥️ Host System"]
        Engine[Execution Engine]
    end

    subgraph Container["🐳 Sandbox Container"]
        direction TB
        Runner[go-executor<br/>UID 65534 / nobody]
        WorkDir[/work<br/>tmpfs 64MB, exec, nosuid]
        TmpDir[/tmp<br/>tmpfs 32MB, noexec]
    end

    Engine -.->|docker create/start| Container
    Runner -->|read/write| WorkDir
    Runner -.x|no network| Internet
    Runner -.x|no new privs| Root
    Runner -.x|cap-drop ALL| Capabilities
    Runner -->|cap-add SETUID/SETGID/KILL| Minimal Capabilities
    Runner -.x|read-only rootfs| Writable Layers
    Runner -.x|pids-limit 64| Fork Bombs
    Runner -.x|memory 512M| OOM
    Runner -.x|cpus 1| CPU Exhaustion
```

**Security Layers:**
1. **Container Isolation** — No network, read-only rootfs, dropped capabilities
2. **User Namespace** — Runs as UID 65534 (nobody), no root access
3. **Resource Limits** — CPU, memory, PIDs, tmpfs quotas
4. **Process Control** — Process group kill on timeout, wait delay
5. **Artifact Validation** — Strict allowlist for compiled outputs

## Testing

```bash
# Unit tests (no Docker required)
go test ./...

# Integration tests (requires Docker + built image)
export TEST_SANDBOX_IMAGE=go-executor:local
go test -count=1 ./integration/...

# Benchmark replay against baseline
go run ./cmd/replay -url http://localhost:3000 -baseline http://localhost:3001 -repeat 10 -concurrency 20
```

## Project Structure

```
GO-Engine/
├── cmd/
│   ├── executor/          # HTTP API server
│   ├── runner/            # Sandbox binary (runs in container)
│   └── replay/            # Benchmark/replay tool
├── internal/
│   ├── api/               # HTTP handlers, queue, auth
│   └── engine/            # Core execution logic, Docker, cache
├── integration/           # Docker-based integration tests
├── Dockerfile             # Multi-stage build for runner image
├── go.mod
└── README.md
```

## Contributing

We welcome contributions! See [CONTRIBUTING.md](CONTRIBUTING.md) for guidelines.

**Good first issues:**
- [Add Go language support](#)
- [Add Rust language support](#)
- [Implement structured logging](#)
- [Add Prometheus metrics endpoint](#)
- [Write integration tests for edge cases](#)

## License

MIT License - see [LICENSE](LICENSE) for details.

---

<div align="center">
  <sub>Built with ❤️ by varadisthedev</sub>
</div>