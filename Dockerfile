# Stage 1: Build the binary
FROM golang:1.27.5 AS builder

WORKDIR /build

COPY go.mod go.sum ./
RUN go mod download

COPY cmd/ ./cmd/
COPY internal/ ./internal/
COPY web/ ./web/
COPY bootloaders/ ./bootloaders/
COPY raspberrypi/ ./raspberrypi/
COPY main.go .

ARG VERSION=dev
ARG TARGETOS=linux
ARG TARGETARCH
RUN CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} go build \
    -a -ldflags="-w -s -X bootimus/internal/server.Version=${VERSION}" \
    -o /out/bootimus-${TARGETOS}-${TARGETARCH} .

# Alias for runtime stage
RUN cp /out/bootimus-${TARGETOS}-${TARGETARCH} /out/bootimus

# Stage for exporting binaries only
FROM scratch AS binaries
COPY --from=builder /out/ /

# Stage 2: Runtime
FROM debian:trixie-slim

RUN apt-get update && apt-get install -y --no-install-recommends \
    wimtools samba ca-certificates libarchive-tools postgresql-client ipmitool \
    && rm -rf /var/lib/apt/lists/*

COPY --from=builder /out/bootimus /bootimus

EXPOSE 69/udp 8080/tcp 8081/tcp 10809/tcp 445/tcp

USER root

VOLUME [ "/data" ]
ENTRYPOINT ["/bootimus"]
CMD ["serve"]
