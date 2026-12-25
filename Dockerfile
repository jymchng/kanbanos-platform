# Build stage
FROM golang:1.27-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download
COPY . .
RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/kanbanos-server ./cmd/server \
 && CGO_ENABLED=0 GOOS=linux go build -ldflags="-s -w" -o /out/kanbanos-worker ./cmd/worker \
 && CGO_ENABLED=0 GOOS=linux go build -ldflags="-s -w" -o /out/kanbanos-mcp-stdio ./cmd/mcp-stdio \
 && CGO_ENABLED=0 GOOS=linux go build -ldflags="-s -w" -o /out/kanbanos-migrate ./cmd/migrate \
 && CGO_ENABLED=0 GOOS=linux go build -ldflags="-s -w" -o /out/kanbanos-bridge ./cmd/bridge \
 && CGO_ENABLED=0 GOOS=linux go build -ldflags="-s -w" -o /out/kanbanos-access-report ./cmd/access-report

# Runtime stage
FROM alpine:3.25
RUN apk add --no-cache ca-certificates tzdata
WORKDIR /app
COPY --from=build /out/ /app/
COPY migrations/ /app/migrations/
USER 65534:65534
ENTRYPOINT ["/app/kanbanos-server"]
