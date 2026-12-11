# Grovix Go execution engine

The LMS continues to wrap source and judge output. This service accepts single runs from the return harness and Visualizer, and ordered batches from the LMS stdin flow.

## Start locally

Use Go 1.23 or newer and Docker in Linux container mode. From this directory in PowerShell:

```powershell
docker build -t grovix-runner:local .
$env:EXECUTION_SERVICE_API_KEY = "local-development-key"
go run ./cmd/executor
```

```powershell
$headers = @{ "X-Internal-Api-Key" = $env:EXECUTION_SERVICE_API_KEY }
$body = '{"language":"python","sourceCode":"print(int(input()) * 2)","stdins":["4\n","7\n"],"timeoutMs":5000}'
Invoke-RestMethod http://127.0.0.1:3000/execute -Method Post -Headers $headers -ContentType application/json -Body $body
```

## Contract

| Route | Behavior |
|---|---|
| POST /execute | Authenticated. Accepts language, sourceCode, optional timeoutMs, and either stdin or stdins. |
| GET /health | Public liveness. |
| GET /health/details | Authenticated readiness and execution statistics. |

Language IDs include c, cpp, java, python, and javascript. Java uses Main.java and the Main entry point. A single run returns stdout, stderr, nullable exitCode, timedOut, and run-only runtimeMs. Compiled languages report cacheHit. A batch returns results in input order. A compilation failure returns HTTP 200 with a top-level compileError. Queue overflow returns 503.

## Configuration

| Variable | Default |
|---|---|
| EXECUTION_SERVICE_API_KEY | Required |
| LISTEN_ADDR | 127.0.0.1:3000, with PORT as an optional port override |
| SANDBOX_IMAGE | grovix-runner:local |
| MAX_CONCURRENT_EXECUTIONS | CPU count minus one, minimum one |
| MAX_QUEUE_SIZE | 16 |
| MAX_BATCH_RUNS | 50 |
| DEFAULT_TIMEOUT_MS | 5000 |
| HARD_MAX_TIMEOUT_MS | 15000 |

## Verification and rollout

Run `go test ./...`. Set `TEST_SANDBOX_IMAGE=grovix-runner:local` and rerun with `-count=1` to exercise the five Docker toolchains.

Deploy to a dedicated Linux worker and set a private LISTEN_ADDR accessible from Express. In staging, compare compiler verdicts and Visualizer traces against the deployed Node service, including batch ordering, compile errors and large output. Replay cold and warm workloads on the same worker class. Include bursts, timeouts and retries, and use measured completed submissions to estimate cost per 1,000 submissions.

Switch the staging Express EXECUTION_SERVICE_URL after compatibility checks pass. Use the same procedure for production and retain the previous Node URL for rollback.

Production rollout, traffic replay through Express, measured capacity and AWS cost comparisons remain pending.

## Replay two engines

Run both services with equivalent limits, then run:

```powershell
go run ./cmd/replay -url http://127.0.0.1:3000 -baseline http://127.0.0.1:3001 -repeat 10 -concurrency 20
```

Set BASELINE_EXECUTION_SERVICE_API_KEY if the baseline uses a different key. Supply the instance hourly compute rate with -hourly-usd to estimate compute cost per 1,000 HTTP completions. The bundled fixtures measure engine requests directly. Use the Express staging flow to measure completed submissions with retries and fallback.

Each input runs in a fresh container. Compiled artifacts are reused across cases and stored in a bounded process-local cache. Container startup is included in the batch wall budget and excluded from each result's runtimeMs. Benchmark long batches against the Node engine before switching exam traffic. The image build uses versioned base tags, and the cache key includes the resolved image ID. Pin a tested image digest for rollout.

## Verification status

The five replay fixtures parse as JSON. The Go test suite and Linux sandbox smoke tests still need a host with Go and a reachable Linux Docker daemon. On the development host, Go was unavailable, the Docker Linux engine pipe was missing, and Docker build could not open its Buildx lock. The Node service remains the active engine until the staging checks pass.
