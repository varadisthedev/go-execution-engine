package api

import (
	"embed"
	"net/http"
)

//go:embed docs/*
var docsFS embed.FS

func serveDocsFile(name, contentType string) http.HandlerFunc {
	data, err := docsFS.ReadFile("docs/" + name)
	if err != nil {
		panic(err)
	}
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", contentType)
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'self' https://cdn.jsdelivr.net; style-src 'unsafe-inline' https://cdn.jsdelivr.net; img-src data:; connect-src 'self'; base-uri 'none'; frame-ancestors 'none'")
		if r.Method != http.MethodHead {
			_, _ = w.Write(data)
		}
	}
}
