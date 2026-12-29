//go:build linux

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/varadisthedev/go-execution-engine/internal/engine"
)

const artifactLimit = 12 << 20

type language struct {
	source       string
	compile, run []string
}

var languages = map[string]language{
	"c":          {"main.c", []string{"gcc", "-O2", "main.c", "-o", "program", "-lm"}, []string{"./program"}},
	"cpp":        {"main.cpp", []string{"g++", "-O2", "-std=c++17", "main.cpp", "-o", "program"}, []string{"./program"}},
	"java":       {"Main.java", []string{"javac", "-proc:none", "--release", "17", "Main.java"}, []string{"java", "-Xmx256m", "-Xss512k", "-cp", ".", "Main"}},
	"python":     {"main.py", nil, []string{"python3", "main.py"}},
	"javascript": {"main.js", nil, []string{"node", "main.js"}},
}

func main() {
	if len(os.Args) == 2 && os.Args[1] == "probe" {
		tools := make(map[string]engine.Toolchain)
		for _, name := range []string{"gcc", "g++", "javac", "java", "python3", "node"} {
			option := "--version"
			if name == "java" || name == "javac" {
				option = "-version"
			}
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			output, err := exec.CommandContext(ctx, name, option).CombinedOutput()
			cancel()
			version, _, _ := strings.Cut(strings.TrimSpace(string(output)), "\n")
			tools[name] = engine.Toolchain{Available: err == nil, Version: version}
		}
		if err := json.NewEncoder(os.Stdout).Encode(engine.Outcome{Toolchains: tools}); err != nil {
			os.Exit(1)
		}
		return
	}
	var job engine.Job
	if err := json.NewDecoder(io.LimitReader(os.Stdin, 32<<20)).Decode(&job); err != nil {
		os.Exit(1)
	}
	outcome, err := execute(job)
	if err != nil {
		outcome.Error = err.Error()
	}
	if err := json.NewEncoder(os.Stdout).Encode(outcome); err != nil {
		os.Exit(1)
	}
}

func execute(job engine.Job) (engine.Outcome, error) {
	lang, ok := languages[job.Language]
	if !ok || job.TimeoutMs <= 0 || job.TimeoutMs > 60000 || job.OutputBytes < 1 || job.OutputBytes > 2<<20 {
		return engine.Outcome{}, errors.New("invalid runner request")
	}
	if job.Compile && len(lang.compile) == 0 {
		return engine.Outcome{}, errors.New("language has no compile step")
	}
	if job.Compile || len(lang.compile) == 0 {
		if err := os.WriteFile(filepath.Join("/work", lang.source), []byte(job.Source), 0444); err != nil {
			return engine.Outcome{}, err
		}
	} else {
		if len(job.Files) == 0 {
			return engine.Outcome{}, errors.New("missing compile artifacts")
		}
		for name, data := range job.Files {
			if !validArtifact(job.Language, name) {
				return engine.Outcome{}, errors.New("invalid compile artifact")
			}
			if err := os.WriteFile(filepath.Join("/work", name), data, 0555); err != nil {
				return engine.Outcome{}, err
			}
		}
	}
	if !job.Compile {
		result, err := run(job, lang.run)
		return engine.Outcome{Result: result}, err
	}
	result, err := run(job, lang.compile)
	if err != nil {
		return engine.Outcome{}, err
	}
	if result.TimedOut {
		return engine.Outcome{Result: engine.Result{CompileError: fmt.Sprintf("Compilation timed out after %dms", job.TimeoutMs), TimedOut: true}}, nil
	}
	if result.ExitCode == nil || *result.ExitCode != 0 {
		diagnostics := strings.TrimSpace(result.Stderr)
		if diagnostics == "" {
			diagnostics = strings.TrimSpace(result.Stdout)
		}
		if diagnostics == "" {
			diagnostics = "Compilation failed"
		}
		return engine.Outcome{Result: engine.Result{CompileError: diagnostics}}, nil
	}
	files, err := collectArtifacts(job.Language)
	return engine.Outcome{Files: files}, err
}

type outputBuffer struct {
	buffer bytes.Buffer
	limit  int
}

func (b *outputBuffer) Write(p []byte) (int, error) {
	size := len(p)
	if remaining := b.limit - b.buffer.Len(); len(p) > remaining {
		p = p[:remaining]
	}
	_, _ = b.buffer.Write(p)
	return size, nil
}

func run(job engine.Job, args []string) (engine.Result, error) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(job.TimeoutMs)*time.Millisecond)
	defer cancel()
	cmd := exec.CommandContext(ctx, args[0], args[1:]...)
	cmd.Dir = "/work"
	cmd.Env = []string{"PATH=/usr/local/bin:/usr/bin:/bin", "HOME=/tmp", "TMPDIR=/tmp", "LANG=C.UTF-8"}
	cmd.Stdin = strings.NewReader(job.Stdin)
	cmd.SysProcAttr = &syscall.SysProcAttr{
		Setpgid:    true,
		Credential: &syscall.Credential{Uid: 65534, Gid: 65534, NoSetGroups: true},
	}
	cmd.Cancel = func() error {
		err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		if errors.Is(err, syscall.ESRCH) {
			return os.ErrProcessDone
		}
		return err
	}
	cmd.WaitDelay = 200 * time.Millisecond
	stdout, stderr := &outputBuffer{limit: job.OutputBytes}, &outputBuffer{limit: job.OutputBytes}
	cmd.Stdout, cmd.Stderr = stdout, stderr
	start := time.Now()
	if err := cmd.Start(); err != nil {
		return engine.Result{}, fmt.Errorf("start toolchain: %w", err)
	}
	err := cmd.Wait()
	runtime := time.Since(start).Milliseconds()
	_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)

	result := engine.Result{Stdout: stdout.buffer.String(), Stderr: stderr.buffer.String(), RuntimeMs: runtime, TimedOut: ctx.Err() != nil}
	if result.TimedOut {
		return result, nil
	}
	var exitErr *exec.ExitError
	if err != nil && !errors.As(err, &exitErr) && !errors.Is(err, exec.ErrWaitDelay) {
		return engine.Result{}, fmt.Errorf("collect toolchain output: %w", err)
	}
	code := cmd.ProcessState.ExitCode()
	if code >= 0 {
		result.ExitCode = &code
	}
	return result, nil
}

func validArtifact(language, name string) bool {
	if name != filepath.Base(name) || strings.ContainsAny(name, "/\\\x00") {
		return false
	}
	if language == "java" {
		return strings.HasSuffix(name, ".class") && len(name) > len(".class")
	}
	return name == "program"
}

func collectArtifacts(language string) (map[string][]byte, error) {
	entries, err := os.ReadDir("/work")
	if err != nil {
		return nil, err
	}
	files := make(map[string][]byte)
	remaining := artifactLimit
	for _, entry := range entries {
		name := entry.Name()
		if !validArtifact(language, name) {
			continue
		}
		if len(files) >= 512 {
			return nil, errors.New("compiler produced too many artifacts")
		}
		data, err := readArtifact(filepath.Join("/work", name), remaining)
		if err != nil {
			return nil, err
		}
		files[name] = data
		remaining -= len(data)
	}
	if len(files) == 0 {
		return nil, errors.New("compiler produced no artifacts")
	}
	return files, nil
}

func readArtifact(path string, limit int) ([]byte, error) {
	fd, err := syscall.Open(path, syscall.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK|syscall.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	file := os.NewFile(uintptr(fd), path)
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("compiler artifact must be a regular file")
	}
	data, err := io.ReadAll(io.LimitReader(file, int64(limit)+1))
	if len(data) > limit {
		return nil, errors.New("compile artifacts exceed size limit")
	}
	return data, err
}
