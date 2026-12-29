package integration

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/varadisthedev/go-execution-engine/internal/engine"
)

func TestDockerToolchains(t *testing.T) {
	image := os.Getenv("TEST_SANDBOX_IMAGE")
	if image == "" {
		t.Skip("set TEST_SANDBOX_IMAGE to a locally built runner image")
	}
	executor := engine.New(image)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	if err := executor.Probe(ctx); err != nil {
		t.Fatal(err)
	}

	programs := map[string]string{
		"c":          "#include <stdio.h>\nint main(void) { int n; if (scanf(\"%d\", &n) != 1) return 1; printf(\"%d\\n\", n * 2); }",
		"cpp":        "#include <iostream>\nint main() { int n; if (!(std::cin >> n)) return 1; std::cout << n * 2 << '\\n'; }",
		"java":       "import java.util.Scanner; public class Main { public static void main(String[] args) { System.out.println(new Scanner(System.in).nextInt() * 2); } }",
		"python":     "print(int(input()) * 2)",
		"javascript": "console.log(Number(require('node:fs').readFileSync(0, 'utf8').trim()) * 2)",
	}

	for language, source := range programs {
		t.Run(language, func(t *testing.T) {
			request := engine.Request{
				Language: language, SourceCode: source,
				Stdins: []string{"4\n", "7\n"}, TimeoutMs: 5000,
			}
			response, err := executor.Execute(ctx, request)
			if err != nil {
				t.Fatal(err)
			}
			if len(response.Results) != 2 {
				t.Fatalf("expected two ordered results, got %+v", response)
			}
			for i, want := range []string{"8\n", "14\n"} {
				got := response.Results[i]
				if got.Stdout != want || got.ExitCode == nil || *got.ExitCode != 0 || got.TimedOut {
					t.Errorf("case %d expected %q and exit 0, got %+v", i, want, got)
				}
			}
		})
	}
}
