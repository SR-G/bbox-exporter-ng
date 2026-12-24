ARG GO_VERSION=1.27.5
FROM --platform=$BUILDPLATFORM golang:${GO_VERSION}-alpine AS build
ARG VERSION=dev
ARG TARGETOS
ARG TARGETARCH

WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} go build -trimpath -ldflags="-s -w -X github.com/SR-G/sul.BuildVersion=${VERSION}" -o /out/bbox-exporter-ng .

FROM gcr.io/distroless/static-debian12:nonroot

EXPOSE 9100
ENTRYPOINT ["/bbox-exporter-ng"]
HEALTHCHECK --interval=30s --timeout=10s --retries=3 --start-period=20s --start-interval=5s CMD ["/sdh", "check-http-code", "--url", "http://127.0.0.1:9100/readyz", "--status-code", "200"]

COPY --from=ghcr.io/sr-g/simple-docker-healthcheck:latest /sdh /sdh
COPY --from=build /out/bbox-exporter-ng /bbox-exporter-ng
