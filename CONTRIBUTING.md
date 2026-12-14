# Contributing to Grovix Execution Engine

Thank you for your interest in contributing! This document provides guidelines for contributing to the project.

## Table of Contents

- [Code of Conduct](#code-of-conduct)
- [Getting Started](#getting-started)
- [Development Workflow](#development-workflow)
- [Coding Standards](#coding-standards)
- [Testing](#testing)
- [Pull Request Process](#pull-request-process)
- [Issue Templates](#issue-templates)
- [Security](#security)

## Code of Conduct

This project follows the [Contributor Covenant Code of Conduct](CODE_OF_CONDUCT.md). By participating, you agree to uphold this code.

## Getting Started

### Prerequisites

- **Go 1.23+**
- **Docker** (Linux containers, Docker Desktop with WSL2 on Windows)
- **Git**
- **Make** (optional, for convenience commands)

### Local Setup

```bash
# 1. Fork and clone the repository
git clone https://github.com/YOUR_USERNAME/GO-Engine.git
cd GO-Engine

# 2. Build the sandbox image
docker build -t grovix-runner:local .

# 3. Run tests to verify setup
go test ./...

# 4. Start the engine locally
export EXECUTION_SERVICE_API_KEY="dev-key"
go run ./cmd/executor
```

### Verify Installation

```bash
# Test single execution
curl -X POST http://localhost:3000/execute \
  -H "X-Internal-Api-Key: dev-key" \
  -H "Content-Type: application/json" \
  -d '{"language":"python","sourceCode":"print(int(input())*2)","stdin":"4\n","timeoutMs":5000}'

# Test batch execution
curl -X POST http://localhost:3000/execute \
  -H "X-Internal-Api-Key: dev-key" \
  -H "Content-Type: application/json" \
  -d '{"language":"python","sourceCode":"print(int(input())*2)","stdins":["4\n","7\n"],"timeoutMs":5000}'
```

## Development Workflow

### Branch Naming

| Type | Pattern | Example |
|------|---------|---------|
| Feature | `feature/<short-description>` | `feature/add-rust-support` |
| Bug Fix | `fix/<short-description>` | `fix/cache-eviction-race` |
| Docs | `docs/<short-description>` | `docs/update-api-reference` |
| Refactor | `refactor/<short-description>` | `refactor/queue-implementation` |
| Test | `test/<short-description>` | `test/add-integration-cases` |

### Commit Messages

Follow [Conventional Commits](https://www.conventionalcommits.org/):

```
<type>[optional scope]: <description>

[optional body]

[optional footer(s)]
```

**Types:** `feat`, `fix`, `docs`, `style`, `refactor`, `perf`, `test`, `chore`, `build`, `ci`

**Examples:**
```
feat(engine): add Go language support
fix(cache): resolve TTL eviction race condition
docs(readme): update API reference with new fields
test(integration): add timeout edge cases
refactor(api): simplify queue acquisition logic
```

### Pull Request Process

1. **Create an issue** (or claim an existing one) before starting work
2. **Fork** the repository and create a feature branch
3. **Write code** following the coding standards below
4. **Add tests** for new functionality
5. **Run the full test suite** locally
6. **Update documentation** if needed
7. **Submit a PR** with a clear description
8. **Address review feedback** promptly
9. **Squash and merge** after approval

### PR Requirements

- [ ] All tests pass (`go test ./...`)
- [ ] Code follows Go standards (`gofmt`, `golint`, `go vet`)
- [ ] New code has test coverage
- [ ] Documentation updated (README, comments, API docs)
- [ ] No breaking changes without discussion
- [ ] Commit history is clean (squash if needed)

## Coding Standards

### Go Style

- Follow [Effective Go](https://go.dev/doc/effective_go) and [Go Code Review Comments](https://github.com/golang/go/wiki/CodeReviewComments)
- Run `gofmt -w .` before committing
- Use `go vet ./...` and `staticcheck ./...` for analysis
- Prefer standard library over external dependencies

### Project Conventions

| Aspect | Convention |
|--------|------------|
| Package names | Lowercase, single word (`engine`, `api`) |
| Exported types | PascalCase (`Request`, `Engine`) |
| Private types | camelCase (`cacheEntry`, `waiter`) |
| Error handling | Return errors, don't panic (except `main`) |
| Context | Pass `context.Context` as first param |
| Interfaces | Define in consumer package, not producer |
| Dependencies | Minimize; vendor only when necessary |

### Security Considerations

- **Never** log sensitive data (API keys, source code, user input)
- **Validate** all inputs at API boundary
- **Use** constant-time comparison for secrets
- **Limit** resource consumption (timeouts, memory, output size)
- **Audit** dependencies regularly (`govulncheck ./...`)

## Testing

### Test Categories

| Category | Location | Command | Requirements |
|----------|----------|---------|--------------|
| Unit | `*_test.go` | `go test ./...` | None |
| Integration | `integration/*_test.go` | `go test -count=1 ./integration/...` | Docker + `TEST_SANDBOX_IMAGE` |
| Replay | `cmd/replay/` | `go run ./cmd/replay ...` | Two running engines |

### Writing Tests

```go
// Unit test example
func TestEngineExecute_SingleRun(t *testing.T) {
    // Arrange
    executor := engine.New("test-image")
    ctx := context.Background()
    
    // Act
    resp, err := executor.Execute(ctx, engine.Request{
        Language: "python",
        SourceCode: "print(42)",
        Stdin: "",
        TimeoutMs: 5000,
    })
    
    // Assert
    assert.NoError(t, err)
    assert.Equal(t, "42\n", resp.Result.Stdout)
}
```

### Integration Test Fixtures

Add test cases to `cmd/replay/fixtures.json`:

```json
[
  {
    "name": "python-basic-arithmetic",
    "request": "{\"language\":\"python\",\"sourceCode\":\"print(int(input())*2)\",\"stdins\":[\"4\\n\",\"7\\n\"],\"timeoutMs\":5000}"
  }
]
```

## Issue Templates

### Good First Issues (Easy)

- **Add language support** — Implement runner logic for Go, Rust, or TypeScript
- **Add structured logging** — Replace `log.Printf` with `slog` or `zap`
- **Add Prometheus metrics** — Export queue depth, latency, error rates
- **Write integration tests** — Cover timeout, OOM, compilation failure cases
- **Improve error messages** — Make compile/runtime errors more actionable
- **Add request ID tracing** — Propagate correlation IDs through the stack

### Medium Issues

- **Implement queue priority lanes** — Separate queues for interactive vs batch
- **Add WebSocket streaming** — Stream stdout/stderr in real-time
- **Optimize cache eviction** — LRU with cost-aware eviction (compile time vs size)
- **Add distributed tracing** — OpenTelemetry integration
- **Implement sandbox pooling** — Pre-warmed containers for lower latency
- **Add rate limiting** — Per-client token bucket at API layer

### Advanced Issues

- **Multi-arch support** — ARM64 runner images
- **Kubernetes operator** — CRD for engine deployment
- **WASM runner** — Alternative to Docker for faster cold starts
- **Plugin system** — Dynamic language toolchain loading
- **Cluster mode** — Horizontal scaling with shared cache

## Code Review Guidelines

### For Authors

- Keep PRs small (< 400 lines changed)
- Write descriptive PR titles and descriptions
- Link related issues (`Fixes #123`)
- Self-review before requesting review
- Respond to feedback within 48 hours

### For Reviewers

- Be constructive and specific
- Focus on correctness, security, maintainability
- Approve when confident; request changes when needed
- Check: tests, docs, security, performance, style

## Release Process

1. Version bump in `go.mod` and `cmd/executor/main.go`
2. Update `CHANGELOG.md`
3. Create git tag: `git tag v0.2.0`
4. GitHub Actions builds and publishes Docker image
5. Draft release notes from PRs

## Getting Help

- **Questions:** Open a [Discussion](https://github.com/grovix/engine/discussions)
- **Bugs:** File an [Issue](https://github.com/grovix/engine/issues/new/choose)
- **Security:** See [SECURITY.md](SECURITY.md)
- **Chat:** Join our [Discord](https://discord.gg/grovix)

## Recognition

Contributors are listed in [AUTHORS.md](AUTHORS.md) and release notes. Thank you! 🙏