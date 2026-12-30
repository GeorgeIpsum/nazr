# syntax=docker/dockerfile:1@sha256:572cebbc2b15e6f84c077742952674889cb63cd5e9b80abdffcbe587b6f19183
# The build stage runs on the builder's own platform and cross-compiles (pure
# Go, CGO off), so multi-arch release builds do not run the compiler under QEMU.
FROM --platform=$BUILDPLATFORM golang:1.26.12@sha256:32e4116251cf38ec753a68834050bf4c973d3fd6678ffc02a0d932d1bcd4b0f3 AS build
ARG VERSION=dev
ARG TARGETOS TARGETARCH
# http2legacy: from Go 1.27 on, x/net/http2 without this tag hands HTTP/2 to
# net/http, which bypasses the frame tee and loses the h2 fingerprint.
ENV CGO_ENABLED=0 GOFLAGS="-mod=readonly -tags=http2legacy" GOWORK=off
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN GOOS=$TARGETOS GOARCH=$TARGETARCH CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X nazr/api/internal/version.Version=${VERSION}" -o /out/nazr ./cmd/nazr
RUN mkdir -p /data

FROM gcr.io/distroless/static:nonroot@sha256:8ce6dd87e9823c5b48dcfb2c8604714ccb351ce59607327bcc4957448da279b5
COPY --from=build /out/nazr /nazr
# Created nonroot-owned so a fresh named volume mounted here inherits it.
COPY --from=build --chown=65532:65532 /data /data
VOLUME /data
EXPOSE 443 80 9090
USER nonroot
ENTRYPOINT ["/nazr"]
CMD ["serve"]
