# syntax=docker/dockerfile:1

# From go.mod, through the Makefile
ARG GO_VERSION

# ── Builder base images ────────────────────────────────────────────────────────
# From b0bbywan/odio-ci images/pins.env (v1.3.0). ARM runs natively under QEMU,
# so CGO needs no cross-compiler. 32-bit ARM uses a Raspberry Pi OS rootfs:
# Debian has no armv6 hard-float port.
FROM debian:trixie-slim AS base-amd64
FROM debian:trixie-slim AS base-arm64
FROM vascoguita/raspios:armhf-trixie-2026-10-06@sha256:ed54fb40af4933b19225c3aff46efb588df7184fde55df76ba76e896d994a353 AS base-arm

# Alpine for its armv6 image, which the Debian one lacks. Only the Go toolchain is
# taken from it, and it does not depend on the libc.
FROM golang:${GO_VERSION}-alpine AS golang

# ── Builder ───────────────────────────────────────────────────────────────────
ARG TARGETARCH
FROM base-${TARGETARCH} AS builder

ARG VERSION=dev
ARG TARGETARCH
ARG TARGETVARIANT

RUN apt-get update && apt-get install -y --no-install-recommends \
    ca-certificates \
    gcc \
    libc6-dev \
    libudev-dev \
    && rm -rf /var/lib/apt/lists/*

COPY --from=golang /usr/local/go /usr/local/go

ENV PATH="/usr/local/go/bin:$PATH"
ENV GOPATH="/go"
ENV CGO_ENABLED=1

WORKDIR /build

COPY go.mod go.sum ./
RUN go mod download

COPY . .

# GOARM is derived from TARGETVARIANT (v6 → 6, v7 → 7) for 32-bit ARM targets
RUN set -eux; \
    if [ "${TARGETARCH}" = "arm" ] && [ -n "${TARGETVARIANT}" ]; then \
        export GOARM="${TARGETVARIANT#v}"; \
    fi; \
    go build \
        -ldflags "-s -w -X 'github.com/b0bbywan/go-mpd-discplayer/cmd.AppVersion=${VERSION}'" \
        -o mpd-discplayer \
        .

# ── Binary export: extracted via --output type=local ─────────────────────────
FROM scratch AS export
COPY --from=builder /build/mpd-discplayer /mpd-discplayer
