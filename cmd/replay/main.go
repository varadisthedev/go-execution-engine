package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strings"
	"sync"
	"time"
)

type fixture struct {
	Name    string
	Request json.RawMessage
}

type output struct {
	Stdout       string
	Stderr       string
	ExitCode     *int
	TimedOut     bool
	CompileError *string
}

type response struct {
	output
	Results []output
}

type observation struct {
	status   int
	duration time.Duration
	digest   [sha256.Size]byte
	timedOut bool
	err      error
}

func endpoint(origin string) (string, error) {
	u, err := url.Parse(origin)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") ||
		u.User != nil || u.RawQuery != "" || u.Fragment != "" || strings.Trim(u.Path, "/") != "" {
		return "", errors.New("endpoint must be an HTTP or HTTPS origin")
	}
	u.Path = "/execute"
	return u.String(), nil
}

func execute(client *http.Client, endpoint, key string, item fixture) (result observation) {
	start := time.Now()
	defer func() { result.duration = time.Since(start) }()
	req, err := http.NewRequest(http.MethodPost, endpoint, bytes.NewReader(item.Request))
	if err != nil {
		result.err = err
		return
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Internal-Api-Key", key)
	res, err := client.Do(req)
	if err != nil {
		result.err = err
		return
	}
	defer res.Body.Close()
	result.status = res.StatusCode
	if res.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 4096))
		return
	}
	const responseLimit = 96 << 20
	data, err := io.ReadAll(io.LimitReader(res.Body, responseLimit+1))
	if err != nil {
		result.err = err
		return
	}
	if len(data) > responseLimit {
		result.err = errors.New("response exceeds replay limit")
		return
	}
	data = bytes.TrimSpace(data)
	var decoded response
	if len(data) == 0 || data[0] != '{' {
		result.err = errors.New("expected a JSON object")
		return
	}
	if err = json.Unmarshal(data, &decoded); err != nil {
		result.err = err
		return
	}
	normalized, err := json.Marshal(decoded)
	if err != nil {
		result.err = err
		return
	}
	result.digest = sha256.Sum256(normalized)
	result.timedOut = decoded.TimedOut
	for _, caseResult := range decoded.Results {
		result.timedOut = result.timedOut || caseResult.TimedOut
	}
	return
}

func replay(client *http.Client, endpoint, key string, fixtures []fixture, repeat, concurrency int) ([]observation, time.Duration) {
	reports := make([]observation, len(fixtures)*repeat)
	jobs := make(chan int)
	var workers sync.WaitGroup
	start := time.Now()
	for i := 0; i < concurrency && i < len(reports); i++ {
		workers.Add(1)
		go func() {
			defer workers.Done()
			for index := range jobs {
				reports[index] = execute(client, endpoint, key, fixtures[index%len(fixtures)])
			}
		}()
	}
	for i := range reports {
		jobs <- i
	}
	close(jobs)
	workers.Wait()
	return reports, time.Since(start)
}

func summarize(label string, reports []observation, elapsed time.Duration, price float64) int {
	var durations []time.Duration
	statuses := make(map[int]int)
	var failures, timeouts int
	for _, item := range reports {
		statuses[item.status]++
		if item.err != nil || item.status != http.StatusOK {
			failures++
			continue
		}
		durations = append(durations, item.duration)
		if item.timedOut {
			timeouts++
		}
	}
	fmt.Printf("%s requests=%d completed=%d failed=%d timeout_requests=%d http_statuses=%v elapsed=%s\n",
		label, len(reports), len(durations), failures, timeouts, statuses, elapsed.Round(time.Millisecond))
	if len(durations) > 0 {
		sort.Slice(durations, func(i, j int) bool { return durations[i] < durations[j] })
		throughput := float64(len(durations)) / elapsed.Seconds()
		fmt.Printf("%s completed_per_second=%.2f p50=%s p95=%s\n", label, throughput,
			durations[(len(durations)*50+99)/100-1].Round(time.Millisecond),
			durations[(len(durations)*95+99)/100-1].Round(time.Millisecond))
		if price > 0 {
			fmt.Printf("%s estimated_compute_usd_per_1000_completed=%.5f\n", label, price*1000/(3600*throughput))
		}
	}
	return failures
}

func run() error {
	target := flag.String("url", "http://localhost:3000", "engine origin")
	baseline := flag.String("baseline", "", "optional legacy engine origin")
	path := flag.String("fixtures", "cmd/replay/fixtures.json", "fixture JSON file")
	repeat := flag.Int("repeat", 1, "repetitions per fixture")
	concurrency := flag.Int("concurrency", 1, "maximum in-flight requests per engine")
	timeout := flag.Duration("timeout", 2*time.Minute, "HTTP request timeout")
	price := flag.Float64("hourly-usd", 0, "optional hourly compute cost per engine host")
	flag.Parse()
	if *repeat < 1 || *repeat > 100000 || *concurrency < 1 || *concurrency > 1000 || *timeout <= 0 || *price < 0 {
		return errors.New("invalid repeat, concurrency, timeout, or price")
	}
	key := os.Getenv("EXECUTION_SERVICE_API_KEY")
	if key == "" {
		return errors.New("set EXECUTION_SERVICE_API_KEY")
	}
	targetURL, err := endpoint(*target)
	if err != nil {
		return err
	}
	var baselineURL string
	if *baseline != "" {
		baselineURL, err = endpoint(*baseline)
		if err != nil {
			return err
		}
	}
	raw, err := os.ReadFile(*path)
	if err != nil {
		return err
	}
	var fixtures []fixture
	if err := json.Unmarshal(raw, &fixtures); err != nil {
		return err
	}
	if len(fixtures) == 0 || len(fixtures) > 100000/ *repeat {
		return errors.New("total replay count must be between 1 and 100000")
	}
	for _, item := range fixtures {
		if item.Name == "" || len(item.Request) == 0 || item.Request[0] != '{' {
			return errors.New("each fixture needs a name and request object")
		}
	}
	client := &http.Client{
		Timeout: *timeout,
		CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	targetReports, elapsed := replay(client, targetURL, key, fixtures, *repeat, *concurrency)
	failed := summarize("engine", targetReports, elapsed, *price)
	if baselineURL != "" {
		baselineKey := os.Getenv("BASELINE_EXECUTION_SERVICE_API_KEY")
		if baselineKey == "" {
			baselineKey = key
		}
		baselineReports, elapsed := replay(client, baselineURL, baselineKey, fixtures, *repeat, *concurrency)
		failed += summarize("baseline", baselineReports, elapsed, *price)
		var differences int
		for i, other := range baselineReports {
			current := targetReports[i]
			if current.err == nil && other.err == nil &&
				(current.status != other.status || current.digest != other.digest) {
				if differences < 10 {
					fmt.Printf("response differs for %q (repetition %d, engine status %d, baseline status %d)\n",
						fixtures[i%len(fixtures)].Name, i/len(fixtures)+1, current.status, other.status)
				}
				differences++
			}
		}
		fmt.Printf("response_differences=%d\n", differences)
		if differences > 0 {
			return errors.New("response parity check failed")
		}
	}
	if failed > 0 {
		return fmt.Errorf("%d requests failed", failed)
	}
	return nil
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

