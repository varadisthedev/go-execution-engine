FROM golang:1.27-bookworm AS build
WORKDIR /src
COPY go.mod ./
COPY internal/engine ./internal/engine
COPY cmd/runner ./cmd/runner
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/runner ./cmd/runner

FROM debian:bookworm-slim
RUN apt-get update \
    && apt-get install -y --no-install-recommends gcc g++ openjdk-17-jdk-headless python3 nodejs \
    && rm -rf /var/lib/apt/lists/*
COPY --from=build /out/runner /usr/local/bin/grovix-runner
ENTRYPOINT ["/usr/local/bin/grovix-runner"]
