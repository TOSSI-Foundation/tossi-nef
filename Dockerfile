# SPDX-FileCopyrightText: 2019 Communication Service/Software Laboratory, National Chiao Tung University (free5GC)
# SPDX-FileCopyrightText: 2026 coRAN LABS Private Limited
# SPDX-FileCopyrightText: 2026 TOSSI Foundation
# SPDX-License-Identifier: Apache-2.0

FROM golang:1.27.2-bookworm AS builder

WORKDIR /src
# Tossi-libs (go.mod: replace => ../tossi-libs) is a second input of the build:
#   docker build --build-context tossilibs=<path to Tossi-libs> ...
COPY --from=tossilibs . /tossi-libs
COPY go.mod go.sum ./
RUN go mod download
COPY . .
ARG VERSION=dev
ARG TOSSI_LDFLAGS
RUN CGO_ENABLED=0 go build -trimpath \
    -ldflags "-s -w ${TOSSI_LDFLAGS}" \
    -o /out/nef ./cmd

FROM alpine:3.24 AS nef

ARG VERSION=dev
ARG VCS_URL=unknown
ARG VCS_REF=unknown
ARG BUILD_DATE=unknown

LABEL org.opencontainers.image.source="${VCS_URL}" \
    org.opencontainers.image.version="${VERSION}" \
    org.opencontainers.image.created="${BUILD_DATE}" \
    org.opencontainers.image.revision="${VCS_REF}" \
    org.opencontainers.image.title="nef" \
    org.opencontainers.image.description="TOSSI Core NEF Network Function" \
    org.opencontainers.image.vendor="TOSSI" \
    org.opencontainers.image.licenses="Apache-2.0"

# tini runs the NEF as PID 1 so it receives SIGTERM and deregisters cleanly
RUN apk add --no-cache tini ca-certificates && \
    addgroup -S tossi && adduser -S -G tossi tossi && \
    mkdir -p /tossi/config /tossi/cert /tossi/log && chown -R tossi:tossi /tossi

USER tossi
WORKDIR /tossi
COPY --from=builder /out/nef ./

EXPOSE 29505
ENTRYPOINT ["/sbin/tini", "--", "./nef"]
CMD ["-c", "./config/nefcfg.yaml"]
