package engine

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os/exec"
	"strings"
	"time"
)

const compileTimeout = 25000
const batchBudget = 30 * time.Second

type Engine struct {
	image string
	cache artifactCache
}

func New(image string) *Engine {
	return &Engine{image: image, cache: artifactCache{
		entries: make(map[[32]byte]cacheEntry),
		pending: make(map[[32]byte]*compileCall),
	}}
}

func (e *Engine) imageID(ctx context.Context) (string, error) {
	output, err := exec.CommandContext(ctx, "docker", "image", "inspect", "--format", "{{.Id}}", "--", e.image).Output()
	if err != nil {
		return "", fmt.Errorf("sandbox image unavailable: %w", err)
	}
	id := strings.TrimSpace(string(output))
	if !strings.HasPrefix(id, "sha256:") || len(id) != 71 {
		return "", errors.New("invalid sandbox image identity")
	}
	return id, nil
}

func (e *Engine) Probe(ctx context.Context) error {
	_, err := e.Toolchains(ctx)
	return err
}

func (e *Engine) Toolchains(ctx context.Context) (map[string]any, error) {
	id, err := e.imageID(ctx)
	if err != nil {
		return nil, err
	}
	outcome, err := e.sandbox(ctx, id, Job{}, true)
	if err != nil {
		return nil, err
	}
	tools := make(map[string]any, len(outcome.Toolchains))
	for _, name := range []string{"gcc", "g++", "javac", "java", "python3", "node"} {
		tool := outcome.Toolchains[name]
		tools[name] = tool
		if !tool.Available {
			err = errors.New("one or more sandbox toolchains unavailable")
		}
	}
	return tools, err
}
func (e *Engine) Execute(ctx context.Context, req Request) (Response, error) {
	image, err := e.imageID(ctx)
	if err != nil {
		return Response{}, err
	}
	var files map[string][]byte
	var cacheHit *bool
	switch req.Language {
	case "c", "cpp", "java":
		key := sha256.Sum256([]byte(image + "\x00" + req.Language + "\x00" + req.SourceCode))
		result, hit, err := e.cache.get(ctx, key, func() (Outcome, error) {
			return e.sandbox(ctx, image, Job{Language: req.Language, Source: req.SourceCode, Compile: true, TimeoutMs: compileTimeout, OutputBytes: 128 << 10}, false)
		})
		if err != nil {
			return Response{}, err
		}
		cacheHit = &hit
		if result.Result.CompileError != "" {
			return Response{Result: Result{CompileError: result.Result.CompileError, CacheHit: cacheHit}}, nil
		}
		files = result.Files
	case "python", "javascript":
	default:
		return Response{}, errors.New("unsupported language")
	}

	run := func(ctx context.Context, input string, outputBytes int) (Result, error) {
		result, err := e.sandbox(ctx, image, Job{Language: req.Language, Source: req.SourceCode, Stdin: input, TimeoutMs: req.TimeoutMs, Files: files, OutputBytes: outputBytes}, false)
		result.Result.CacheHit = cacheHit
		return result.Result, err
	}
	if req.Stdins == nil {
		result, err := run(ctx, req.Stdin, 2<<20)
		return Response{Result: result}, err
	}
	batch, cancel := context.WithTimeout(ctx, batchBudget)
	defer cancel()
	results := make([]Result, 0, len(req.Stdins))
	for _, input := range req.Stdins {
		if err := ctx.Err(); err != nil {
			return Response{}, err
		}
		if batch.Err() != nil {
			results = append(results, Result{TimedOut: true, CacheHit: cacheHit})
			continue
		}
		result, err := run(batch, input, 128<<10)
		if err != nil {
			if batch.Err() == nil || ctx.Err() != nil {
				return Response{}, err
			}
			result = Result{TimedOut: true, CacheHit: cacheHit}
		}
		results = append(results, result)
	}
	return Response{Results: results}, nil
}

type limitedBuffer struct {
	buffer    bytes.Buffer
	remaining int
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	size := len(p)
	if len(p) > b.remaining {
		p = p[:b.remaining]
	}
	b.remaining -= len(p)
	_, _ = b.buffer.Write(p)
	return size, nil
}

func (e *Engine) sandbox(ctx context.Context, image string, job Job, probe bool) (Outcome, error) {
	var nonce [16]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return Outcome{}, err
	}
	name := "go-executor-" + hex.EncodeToString(nonce[:])
	payload, err := json.Marshal(job)
	if err != nil {
		return Outcome{}, err
	}
	args := []string{"create", "--rm", "--name", name, "--pull", "never", "--interactive",
		"--label", "org.go-executor.role=sandbox", "--network", "none", "--read-only", "--security-opt", "no-new-privileges",
		"--cap-drop", "ALL", "--cap-add", "SETUID", "--cap-add", "SETGID", "--cap-add", "KILL",
		"--pids-limit", "64", "--cpus", "1", "--memory", "512m", "--memory-swap", "512m",
		"--tmpfs", "/work:rw,exec,nosuid,nodev,size=64m,mode=1777",
		"--tmpfs", "/tmp:rw,noexec,nosuid,nodev,size=32m,mode=1777",
		"--log-driver", "none", image}
	if probe {
		args = append(args, "probe")
	}
	defer func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		cmd := exec.CommandContext(cleanup, "docker", "rm", "-f", name)
		if output, err := cmd.CombinedOutput(); err != nil && !strings.Contains(string(output), "No such container") {
			log.Printf("sandbox cleanup failed for %s: %v", name, err)
		}
	}()
	setup, cancelSetup := context.WithTimeout(ctx, 10*time.Second)
	create := exec.CommandContext(setup, "docker", args...)
	create.WaitDelay = time.Second
	_, createErr := create.Output()
	cancelSetup()
	if createErr != nil {
		return Outcome{}, fmt.Errorf("create sandbox: %w", createErr)
	}
	run, cancel := context.WithTimeout(ctx, time.Duration(job.TimeoutMs)*time.Millisecond+10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(run, "docker", "start", "--attach", "--interactive", name)
	cmd.WaitDelay = time.Second
	cmd.Stdin = bytes.NewReader(payload)
	output := &limitedBuffer{remaining: 32 << 20}
	cmd.Stdout = output
	if err := cmd.Run(); err != nil {
		if run.Err() != nil {
			return Outcome{}, run.Err()
		}
		return Outcome{}, fmt.Errorf("run sandbox: %w", err)
	}

	var outcome Outcome
	if err := json.Unmarshal(output.buffer.Bytes(), &outcome); err != nil {
		return Outcome{}, fmt.Errorf("invalid sandbox result: %w", err)
	}
	if outcome.Error != "" {
		return Outcome{}, errors.New(outcome.Error)
	}
	return outcome, nil
}
