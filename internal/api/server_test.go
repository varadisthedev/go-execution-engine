package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/varadisthedev/go-execution-engine/internal/engine"
)

type fakeExecutor struct {
	run        func(engine.Request) engine.Response
	probeError error
}

func (f fakeExecutor) Execute(_ context.Context, request engine.Request) (engine.Response, error) {
	return f.run(request), nil
}

func (f fakeExecutor) Probe(context.Context) error {
	return f.probeError
}

func call(handler http.Handler, method, path, key, body string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(method, path, strings.NewReader(body))
	request.Header.Set("X-Internal-Api-Key", key)
	request.Header.Set("Content-Type", "application/json")
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	return recorder
}

func TestSingleRunContract(t *testing.T) {
	handler := New(Config{APIKey: "secret"}, fakeExecutor{
		run: func(request engine.Request) engine.Response {
			if request.Language != "python" || request.SourceCode != "print(input())" || request.Stdin != "hello\n" ||
				request.Stdins != nil || request.TimeoutMs != 15000 {
				t.Fatalf("unexpected request %#v", request)
			}
			exit := 0
			return engine.Response{Result: engine.Result{Stdout: "hello\n", ExitCode: &exit, RuntimeMs: 37}}
		},
	})
	response := call(handler, "POST", "/execute", "secret",
		`{"language":"python","sourceCode":"print(input())","stdin":"hello\n","timeoutMs":20000}`)
	assertContract(t, response, 200,
		`{"stdout":"hello\n","stderr":"","exitCode":0,"timedOut":false,"runtimeMs":37}`)
}

func TestBatchContract(t *testing.T) {
	hit := false
	exit := 0
	handler := New(Config{APIKey: "secret"}, fakeExecutor{
		run: func(request engine.Request) engine.Response {
			if len(request.Stdins) != 2 || request.Stdins[0] != "1\n" || request.Stdins[1] != "2\n" ||
				request.TimeoutMs != 1200 {
				t.Fatalf("unexpected batch %#v", request)
			}
			if request.SourceCode == "broken" {
				return engine.Response{Result: engine.Result{CompileError: "compiler error", CacheHit: &hit}}
			}
			return engine.Response{Results: []engine.Result{
				{Stdout: "1\n", ExitCode: &exit, RuntimeMs: 4, CacheHit: &hit},
				{TimedOut: true, CacheHit: &hit},
			}}
		},
	})
	data := `{"language":"java","sourceCode":"public class Main {}","stdins":["1\n","2\n"],"timeoutMs":1200}`
	assertContract(t, call(handler, "POST", "/execute", "secret", data), 200,
		`{"results":[{"stdout":"1\n","stderr":"","exitCode":0,"timedOut":false,"runtimeMs":4,"cacheHit":false},{"stdout":"","stderr":"","exitCode":null,"timedOut":true,"runtimeMs":0,"cacheHit":false}]}`)
	broken := strings.Replace(data, "public class Main {}", "broken", 1)
	assertContract(t, call(handler, "POST", "/execute", "secret", broken), 200,
		`{"stdout":"","stderr":"","exitCode":null,"timedOut":false,"runtimeMs":0,"compileError":"compiler error","cacheHit":false}`)
}

func TestAuthValidationAndHealth(t *testing.T) {
	handler := New(Config{APIKey: "secret"}, fakeExecutor{probeError: errors.New("unavailable")})
	assertContract(t, call(handler, "POST", "/execute", "", "invalid"), 401, `{"error":"Unauthorized"}`)
	assertContract(t, call(handler, "POST", "/execute", "secret", "invalid"), 400, `{"error":"Invalid request body"}`)
	assertContract(t, call(handler, "POST", "/execute", "secret", strings.Repeat(" ", maxBodyBytes+1)), 413, `{"error":"Request body too large"}`)
	assertContract(t, call(handler, "POST", "/execute", "secret", `{"language":"java","sourceCode":"x","stdins":[]}`), 400, `{"error":"stdins must hold 1-50 entries"}`)
	assertContract(t, call(handler, "GET", "/health/details", "", ""), 401, `{"error":"Unauthorized"}`)
	if got := call(handler, "GET", "/health", "", ""); got.Code != 200 {
		t.Fatalf("public liveness status = %d", got.Code)
	}
	if got := call(handler, "GET", "/health/details", "secret", ""); got.Code != 503 {
		t.Fatalf("degraded readiness status = %d", got.Code)
	}
}

func TestQueueReleasesCancelledWait(t *testing.T) {
	q := queue{stats: queueStats{MaxConcurrent: 1, MaxQueue: 1}}
	if err := q.acquire(context.Background()); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	finished := make(chan error, 1)
	go func() { finished <- q.acquire(ctx) }()

	deadline := time.Now().Add(time.Second)
	for q.snapshot().Queued != 1 {
		if time.Now().After(deadline) {
			t.Fatal("request did not enter queue")
		}
		time.Sleep(time.Millisecond)
	}
	if err := q.acquire(context.Background()); !errors.Is(err, errBusy) {
		t.Fatalf("full queue returned %v", err)
	}
	cancel()
	select {
	case err := <-finished:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("cancelled request returned %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("cancelled request stayed blocked")
	}
	q.release()
	if stats := q.snapshot(); stats.Active != 0 || stats.Queued != 0 || stats.Rejected != 1 {
		t.Fatalf("queue slot leaked: %+v", stats)
	}
}

func assertContract(t *testing.T, response *httptest.ResponseRecorder, wantStatus int, wantJSON string) {
	t.Helper()
	var got, want any
	if err := json.Unmarshal(response.Body.Bytes(), &got); err != nil {
		t.Fatalf("invalid response %s: %v", response.Body, err)
	}
	if err := json.Unmarshal([]byte(wantJSON), &want); err != nil {
		t.Fatalf("invalid fixture %s: %v", wantJSON, err)
	}
	gotCanonical, _ := json.Marshal(got)
	wantCanonical, _ := json.Marshal(want)
	if response.Code != wantStatus || string(gotCanonical) != string(wantCanonical) {
		t.Fatalf("got %d %s, want %d %s", response.Code, gotCanonical, wantStatus, wantCanonical)
	}
}
