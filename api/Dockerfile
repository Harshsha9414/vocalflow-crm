# syntax=docker/dockerfile:1

# CGO is required for the in-process Parakeet recogniser, so the build and
# runtime images are Debian (glibc), not Alpine.

FROM golang:1.27.4-bookworm AS build
RUN apt-get update \
    && apt-get install -y --no-install-recommends g++ bzip2 curl ca-certificates \
    && rm -rf /var/lib/apt/lists/*

WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download

COPY . .

# Production: a compiled binary, not `go run`.
ENV CGO_ENABLED=1
RUN go build -trimpath -ldflags="-s -w" -o /out/vocalflow-api ./cmd/server

# sherpa-onnx ships shared objects; copy the set matching the target arch.
RUN mkdir -p /out/lib \
    && case "$(go env GOARCH)" in \
         arm64) LIB=aarch64-unknown-linux-gnu ;; \
         amd64) LIB=x86_64-unknown-linux-gnu ;; \
         *)     LIB=arm-unknown-linux-gnueabihf ;; \
       esac \
    && cp "$(go list -m -f '{{.Dir}}' github.com/k2-fsa/sherpa-onnx-go-linux/v2)/lib/$LIB/"*.so /out/lib/

# Bake the local STT model so `docker compose up --build` needs no manual
# download. Parakeet TDT 0.6B v2 int8 is English-only, CPU-fast, and much more
# accurate on names than the previous 26M Moonshine Tiny model.
RUN curl -sL -o /tmp/model.tar.bz2 \
      "https://github.com/k2-fsa/sherpa-onnx/releases/download/asr-models/sherpa-onnx-nemo-parakeet-tdt-0.6b-v2-int8.tar.bz2" \
    && mkdir -p /out/models \
    && tar -xjf /tmp/model.tar.bz2 -C /out/models --strip-components=1 \
    && rm /tmp/model.tar.bz2 \
    && rm -rf /out/models/test_wavs

FROM debian:bookworm-slim
RUN apt-get update \
    && apt-get install -y --no-install-recommends libstdc++6 ca-certificates \
    && rm -rf /var/lib/apt/lists/* \
    && adduser --system --uid 10001 --home /app app

WORKDIR /app

COPY --from=build /out/lib /usr/local/lib/vocalflow
COPY --from=build /out/models /models
COPY --from=build /out/vocalflow-api /usr/local/bin/vocalflow-api

RUN ldconfig

ENV LD_LIBRARY_PATH=/usr/local/lib/vocalflow
ENV MODEL_DIR=/models
ENV ADDR=:8080

USER app
EXPOSE 8080
ENTRYPOINT ["/usr/local/bin/vocalflow-api"]
