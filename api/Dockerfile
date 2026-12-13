# syntax=docker/dockerfile:1

# No CGO: speech recognition is a remote call to Sarvam, so there is no local
# ONNX runtime and no model to bake into the image.

FROM golang:1.27.4-bookworm AS build

WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download

COPY . .

# Production: a compiled binary, not `go run`.
ENV CGO_ENABLED=0
RUN go build -trimpath -ldflags="-s -w" -o /out/vocalflow-api ./cmd/server

FROM debian:bookworm-slim
RUN apt-get update \
    && apt-get install -y --no-install-recommends ca-certificates \
    && rm -rf /var/lib/apt/lists/* \
    && adduser --system --uid 10001 --home /app app

WORKDIR /app

COPY --from=build /out/vocalflow-api /usr/local/bin/vocalflow-api

ENV ADDR=:8080

USER app
EXPOSE 8080
ENTRYPOINT ["/usr/local/bin/vocalflow-api"]
