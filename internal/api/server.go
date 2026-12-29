package api

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net/http"
	"runtime"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/varadisthedev/go-execution-engine/internal/engine"
)

const maxBodyBytes = 256 * 1024

type Executor interface {
	Execute(context.Context, engine.Request) (engine.Response, error)
	Probe(context.Context) error
}

type toolchainReporter interface {
	Toolchains(context.Context) (map[string]any, error)
}

type Config struct {
	APIKey           string
	MaxConcurrent    int
	MaxQueue         int
	MaxBatch         int
	DefaultTimeoutMs int
	HardMaxTimeoutMs int
	Version          string
}

type server struct {
	config         Config
	executor       Executor
	queue          queue
	key            [sha256.Size]byte
	started        time.Time
	admitted       atomic.Uint64
	queueWaitNanos atomic.Uint64
}

func New(config Config, executor Executor) http.Handler {
	if config.MaxConcurrent <= 0 {
		config.MaxConcurrent = 2
	}
	if config.MaxQueue < 0 {
		config.MaxQueue = 0
	}
	if config.MaxBatch <= 0 {
		config.MaxBatch = 50
	}
	if config.DefaultTimeoutMs <= 0 {
		config.DefaultTimeoutMs = 5000
	}
	if config.HardMaxTimeoutMs <= 0 {
		config.HardMaxTimeoutMs = 15000
	}
	s := &server{
		config:   config,
		executor: executor,
		queue: queue{stats: queueStats{
			MaxConcurrent: config.MaxConcurrent,
			MaxQueue:      config.MaxQueue,
		}},
		key:     sha256.Sum256([]byte(config.APIKey)),
		started: time.Now(),
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", serveDocsFile("index.html", "text/html; charset=utf-8"))
	mux.HandleFunc("GET /docs", serveDocsFile("swagger.html", "text/html; charset=utf-8"))
	mux.HandleFunc("GET /docs/swagger.js", serveDocsFile("swagger.js", "application/javascript; charset=utf-8"))
	mux.HandleFunc("GET /openapi.json", serveDocsFile("openapi.json", "application/json; charset=utf-8"))
	mux.HandleFunc("POST /execute", s.auth(s.execute))
	mux.HandleFunc("GET /health", s.health)
	mux.HandleFunc("GET /health/details", s.auth(s.healthDetails))
	return mux
}

func (s *server) auth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		key := sha256.Sum256([]byte(r.Header.Get("X-Internal-Api-Key")))
		if s.config.APIKey == "" || subtle.ConstantTimeCompare(key[:], s.key[:]) != 1 {
			writeError(w, http.StatusUnauthorized, "Unauthorized")
			return
		}
		next(w, r)
	}
}

type executeBody struct {
	Language   string          `json:"language"`
	SourceCode string          `json:"sourceCode"`
	Stdin      string          `json:"stdin"`
	Stdins     []string        `json:"stdins"`
	TimeoutMs  json.RawMessage `json:"timeoutMs"`
}

func (s *server) execute(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxBodyBytes)
	defer r.Body.Close()
	body, err := readBody(r.Body)
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			writeError(w, http.StatusRequestEntityTooLarge, "Request body too large")
		} else {
			writeError(w, http.StatusBadRequest, "Invalid request body")
		}
		return
	}
	if body.Stdins != nil && (len(body.Stdins) == 0 || len(body.Stdins) > s.config.MaxBatch) {
		writeError(w, http.StatusBadRequest, "stdins must hold 1-"+strconv.Itoa(s.config.MaxBatch)+" entries")
		return
	}
	switch body.Language {
	case "c", "cpp", "java", "python", "javascript":
	default:
		writeError(w, http.StatusBadRequest, "Unsupported language")
		return
	}
	if body.SourceCode == "" {
		writeError(w, http.StatusBadRequest, "sourceCode is required")
		return
	}

	ctx := r.Context()
	queueStart := time.Now()
	if err := s.queue.acquire(ctx); err != nil {
		if errors.Is(err, errBusy) {
			writeError(w, http.StatusServiceUnavailable, errBusy.Error())
		}
		return
	}
	defer s.queue.release()
	s.queueWaitNanos.Add(uint64(time.Since(queueStart)))
	s.admitted.Add(1)

	response, err := s.executor.Execute(ctx, engine.Request{
		Language: body.Language, SourceCode: body.SourceCode, Stdin: body.Stdin,
		Stdins: body.Stdins, TimeoutMs: s.resolveTimeout(body.TimeoutMs),
	})
	if ctx.Err() != nil {
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Execution failed")
		return
	}
	if body.Stdins == nil || response.Result.CompileError != "" {
		writeJSON(w, http.StatusOK, response.Result)
		return
	}
	if len(response.Results) != len(body.Stdins) {
		writeError(w, http.StatusInternalServerError, "Execution failed")
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Results []engine.Result `json:"results"`
	}{Results: response.Results})
}

func readBody(reader io.Reader) (executeBody, error) {
	raw, err := io.ReadAll(reader)
	var body executeBody
	if err != nil || len(raw) == 0 {
		return body, err
	}
	err = json.Unmarshal(raw, &body)
	return body, err
}

func (s *server) resolveTimeout(raw json.RawMessage) int {
	value := float64(s.config.DefaultTimeoutMs)
	var number float64
	if len(raw) != 0 {
		if err := json.Unmarshal(raw, &number); err != nil {
			var str string
			if json.Unmarshal(raw, &str) == nil {
				number, _ = strconv.ParseFloat(strings.TrimSpace(str), 64)
			}
		}
	}
	if number > 0 && !math.IsInf(number, 0) {
		value = number
	}
	return max(1, int(min(value, float64(s.config.HardMaxTimeoutMs))))
}

func (s *server) health(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, s.healthBody())
}

func (s *server) healthBody() map[string]any {
	return map[string]any{
		"status": "ok", "service": "execution-service", "version": s.config.Version,
		"timestamp": time.Now().UTC(), "goVersion": runtime.Version(),
		"uptime": time.Since(s.started).Seconds(),
	}
}

func (s *server) healthDetails(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	body := s.healthBody()
	toolchains := map[string]any{}
	var err error
	if reporter, ok := s.executor.(toolchainReporter); ok {
		toolchains, err = reporter.Toolchains(ctx)
		if javac, found := toolchains["javac"]; found {
			body["jdk"] = map[string]any{"available": err == nil, "jdk": javac}
		}
	} else {
		err = s.executor.Probe(ctx)
	}
	body["toolchains"] = toolchains
	body["execution"] = s.queue.snapshot()
	body["metrics"] = map[string]any{
		"admitted":    s.admitted.Load(),
		"queueWaitMs": s.queueWaitNanos.Load() / uint64(time.Millisecond),
	}
	status := http.StatusOK
	if err != nil {
		body["status"] = "degraded"
		status = http.StatusServiceUnavailable
	}
	writeJSON(w, status, body)
}

func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]string{"error": message})
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
