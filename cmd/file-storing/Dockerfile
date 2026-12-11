FROM golang:1.24-alpine AS builder
WORKDIR /src

COPY go.mod go.sum ./
RUN go mod download

COPY cmd/file-storing ./cmd/file-storing
COPY internal/httpx ./internal/httpx
COPY internal/storing ./internal/storing

RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/file-storing ./cmd/file-storing

FROM alpine:3.21
RUN adduser -D -u 10001 appuser && mkdir -p /data/files && chown -R appuser:appuser /data
WORKDIR /app
COPY --from=builder /out/file-storing /app/file-storing
USER appuser

EXPOSE 8081
ENTRYPOINT ["/app/file-storing"]
