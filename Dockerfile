# syntax=docker/dockerfile:1

FROM golang:1.27.1-alpine3.24 AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build \
    -trimpath \
    -buildvcs=false \
    -ldflags="-s -w" \
    -o /out/monitor \
    ./cmd/monitor

FROM alpine:3.24.4

RUN apk add --no-cache ca-certificates tzdata \
    && addgroup -S app \
    && adduser -S -G app -h /app app \
    && mkdir -p /data \
    && chown app:app /data

WORKDIR /app

COPY --from=build /out/monitor /usr/local/bin/monitor

ENV APP_LISTEN_ADDR=:8080 \
    DB_PATH=/data/heater.db

USER app

EXPOSE 8080

VOLUME ["/data"]

HEALTHCHECK --interval=30s --timeout=5s --start-period=10s --retries=3 \
    CMD wget -qO- http://127.0.0.1:8080/health >/dev/null || exit 1

ENTRYPOINT ["/usr/local/bin/monitor"]
