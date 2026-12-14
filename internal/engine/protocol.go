package engine

type Request struct {
	Language, SourceCode, Stdin string
	Stdins                      []string
	TimeoutMs                   int
}

type Result struct {
	Stdout       string `json:"stdout"`
	Stderr       string `json:"stderr"`
	ExitCode     *int   `json:"exitCode"`
	TimedOut     bool   `json:"timedOut"`
	RuntimeMs    int64  `json:"runtimeMs"`
	CompileError string `json:"compileError,omitempty"`
	CacheHit     *bool  `json:"cacheHit,omitempty"`
}

type Response struct {
	Result  Result
	Results []Result
}

// Job is the private executor-to-runner protocol.
type Job struct {
	Language, Source, Stdin string
	TimeoutMs, OutputBytes  int
	Compile                 bool
	Files                   map[string][]byte
}

type Outcome struct {
	Result     Result
	Files      map[string][]byte
	Error      string
	Toolchains map[string]Toolchain
}

type Toolchain struct {
	Available bool   `json:"available"`
	Version   string `json:"version,omitempty"`
}
