# Build the e2e harness inside a container so the repository never depends on
# a host-built binary (docker/e2e/bin/e2e is intentionally unused).
# Go version is pinned to the .tool-versions baseline (1.26.12).

FROM golang:1.26.12-alpine AS build
WORKDIR /src
ENV CGO_ENABLED=0 \
    GOFLAGS=-mod=mod \
    GOPROXY=https://proxy.golang.org,direct
COPY go.mod go.sum ./
RUN go mod download
COPY main.go ./
RUN go build -trimpath -ldflags="-s -w" -o /out/e2e .

FROM alpine:3.20
COPY --from=build /out/e2e /bin/e2e
ENTRYPOINT ["/bin/e2e"]
