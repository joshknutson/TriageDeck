# syntax=docker/dockerfile:1

FROM --platform=$BUILDPLATFORM golang:1.27-alpine AS builder
WORKDIR /src

COPY go.mod go.sum ./
RUN go mod download

COPY cmd ./cmd
COPY internal ./internal

ARG TARGETOS=linux
ARG TARGETARCH=amd64
ARG VERSION=dev
ARG COMMIT=none
ARG BUILD_DATE=unknown

RUN CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} \
    go build -trimpath \
    -ldflags="-s -w -X main.version=${VERSION} -X main.commit=${COMMIT} -X main.date=${BUILD_DATE}" \
    -o /out/triagedeck ./cmd/triagedeck

FROM gcr.io/distroless/static-debian12:nonroot
WORKDIR /data

COPY --from=builder /out/triagedeck /usr/local/bin/triagedeck

EXPOSE 3325
VOLUME ["/data"]

ENTRYPOINT ["/usr/local/bin/triagedeck"]
CMD ["--addr", "0.0.0.0:3325", "--db", "/data/triagedeck.db", "--config", "/data/config.yaml", "--env", "/data/.env"]
