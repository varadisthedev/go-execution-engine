# Security Policy

## Supported Versions

| Version | Supported          |
| ------- | ------------------ |
| 0.1.x   | :white_check_mark: |
| < 0.1   | :x:                |

## Reporting a Vulnerability

**Please do not report security vulnerabilities through public GitHub issues.**

Instead, please report them via email to **security@varad.dev**.

You should receive a response within 48 hours. If for some reason you do not, please follow up via email to ensure we received your original message.

Please include the following information:
- Type of issue (e.g., buffer overflow, SQL injection, authentication bypass)
- Full paths of source file(s) related to the issue
- Location of the affected source code (tag/branch/commit or URL)
- Step-by-step instructions to reproduce the issue
- Proof-of-concept or exploit code (if possible)
- Impact of the issue, including how an attacker might exploit it

## Security Architecture

The Go Execution Engine is designed with defense-in-depth:

### Sandbox Isolation
- **No network access** - Containers run with `--network=none`
- **Read-only rootfs** - `--read-only` prevents filesystem modification
- **Dropped capabilities** - `--cap-drop=ALL` with minimal `--cap-add`
- **User namespace** - Runs as UID 65534 (nobody), never root
- **Resource limits** - CPU, memory, PIDs, tmpfs quotas enforced
- **No new privileges** - `--security-opt=no-new-privileges`

### API Security
- **API Key Authentication** - HMAC-SHA256 constant-time comparison
- **Rate Limiting** - Queue with configurable max concurrent/queued
- **Request Size Limits** - 256KB max body, 2MB output limit
- **Timeout Enforcement** - Per-case and batch budget timeouts

### Supply Chain
- **Pinned base images** - Versioned tags in Dockerfile
- **Minimal dependencies** - Standard library preferred
- **Static compilation** - `CGO_ENABLED=0` for runner binary
- **Multi-stage builds** - Build tools not in final image

## Known Security Considerations

### Docker Socket Access
The engine requires access to the Docker socket (`/var/run/docker.sock`). This grants significant privileges. Mitigations:
- Run engine on dedicated worker nodes
- Use rootless Docker where possible
- Restrict network access to engine host

### Compilation Cache
The cache stores compiled artifacts in process memory. Considerations:
- Cache key includes source code hash (prevents collision)
- TTL and size limits prevent unbounded growth
- No persistence across restarts

### Timeout Handling
- Process group kill on timeout prevents zombies
- Wait delay ensures cleanup
- Batch budget prevents cascade timeouts

## Security Best Practices for Deployments

1. **Use a strong API key** - Generate with `openssl rand -hex 32`
2. **Run on isolated hosts** - Dedicated execution workers
3. **Network segmentation** - Engine only accessible from trusted services
4. **Monitor health endpoints** - Alert on `/health/details` degraded status
5. **Regular image updates** - Rebuild runner image for security patches
6. **Audit logs** - Centralize and monitor execution logs
7. **Limit concurrent executions** - Prevent resource exhaustion

## Vulnerability Disclosure Timeline

| Phase | Timeline |
|-------|----------|
| Initial Response | 48 hours |
| Triage | 1 week |
| Fix Development | 2-4 weeks |
| Coordinated Disclosure | 90 days max |

We aim to patch critical vulnerabilities within 2 weeks of confirmation.

## Security Contacts

- **Security Email**: security@varad.dev
- **PGP Key**: Available on request

## Bug Bounty

We do not currently offer a formal bug bounty program, but we acknowledge security researchers in our [Hall of Fame](https://github.com/varadisthedev/go-execution-engine/security/advisories) and release notes.

---

*Last updated: December 2024*