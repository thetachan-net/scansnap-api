# syntax=docker/dockerfile:1

FROM --platform=$BUILDPLATFORM golang:1.24-trixie AS builder
ARG TARGETOS
ARG TARGETARCH
WORKDIR /src

COPY go.mod ./
COPY main.go openapi.yaml ./
COPY internal ./internal

RUN CGO_ENABLED=0 GOOS="${TARGETOS}" GOARCH="${TARGETARCH}" go build -trimpath -ldflags="-s -w" -o /out/scansnap-api .

FROM debian:trixie-slim AS runtime
RUN apt-get update && apt-get install -y --no-install-recommends \
        libsane1 \
        sane-utils \
        usbutils \
        curl \
    && rm -rf /var/lib/apt/lists/* \
    && mkdir -p /var/lib/snmp/cert_indexes \
    && if [ -f /etc/sane.d/fujitsu.conf ] && ! grep -Eq '^[[:space:]]*usb[[:space:]]+0x04c5[[:space:]]+0x162c\b' /etc/sane.d/fujitsu.conf; then \
           printf '\n# PFU ScanSnap iX1300\nusb 0x04c5 0x162c\n' >> /etc/sane.d/fujitsu.conf; \
       fi \
    && printf 'fujitsu\n' > /etc/sane.d/dll.conf \
    && rm -f /etc/sane.d/dll.d/*

COPY --from=builder /out/scansnap-api /usr/local/bin/scansnap-api

ENV LISTEN_ADDR="[::]:8090" \
    ALLOWED_CIDRS="127.0.0.0/8,::1/128,10.0.0.0/8,172.16.0.0/12,192.168.0.0/16,100.64.0.0/10,fd7a:115c:a1e0::/48" \
    LOG_LEVEL="info"

EXPOSE 8090

ENTRYPOINT ["/usr/local/bin/scansnap-api"]
