# syntax=docker/dockerfile:1
FROM --platform=$BUILDPLATFORM golang:1.25-bookworm AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd ./cmd
COPY internal ./internal
ARG TARGETOS
ARG TARGETARCH
RUN mkdir -p /out/data && CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH \
    go build -trimpath -ldflags="-s -w" -o /out/heal-agent ./cmd/heal-agent

FROM alpine:3.21
RUN apk add --no-cache git ca-certificates
COPY --from=build /out/heal-agent /usr/local/bin/heal-agent
COPY --from=build /out/data /data
WORKDIR /data
ENV HEAL_AGENT_DB_PATH=/data/heal-agent.db
ENV HEAL_AGENT_LISTEN_ADDR=:8080
ENTRYPOINT ["/usr/local/bin/heal-agent", "serve"]
