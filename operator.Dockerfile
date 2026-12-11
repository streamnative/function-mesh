FROM --platform=$BUILDPLATFORM golang:1.26.12-trixie@sha256:a4e5273a163a48d467ecdf092c9c56e64c3c5d239912fd283b6185c7876da915 AS builder

ARG TARGETOS
ARG TARGETARCH

WORKDIR /workspace/api
COPY api/ .
RUN go mod download

WORKDIR /workspace
COPY go.mod go.mod
COPY go.sum go.sum
RUN go mod download

COPY main.go main.go
COPY pkg/ pkg/
COPY controllers/ controllers/
COPY utils/ utils/

RUN CGO_ENABLED=0 GOOS=${TARGETOS:-linux} GOARCH=${TARGETARCH} GO111MODULE=on go build -p=2 -trimpath -o /workspace/manager main.go

FROM alpine:3.25@sha256:69447917796609cfd4bc55d0e4989e311549510ca3c5ee4eb768e25dce5f78bc

ENV GID=10001
ENV UID=10000
ENV USER=pulsar

RUN apk upgrade --no-cache \
    && apk add tzdata --no-cache \
    && addgroup -g $GID pulsar \
    && adduser -u $UID -G pulsar -D -g '' $USER

COPY --from=builder /workspace/manager /manager

USER $USER

ENTRYPOINT ["/manager"]
