# syntax=docker/dockerfile:1@sha256:572cebbc2b15e6f84c077742952674889cb63cd5e9b80abdffcbe587b6f19183
# The build stage runs on the builder's own platform and cross-compiles (pure
# Go, CGO off), so multi-arch release builds do not run the compiler under QEMU.
FROM --platform=$BUILDPLATFORM golang:1.27.5@sha256:3e9fdd830830e9c6005d172aefd8a14aa1fd193c9975c6cb244b7810173f6d1a AS build
ARG VERSION=dev
ARG TARGETOS TARGETARCH
# http2legacy: from Go 1.27 on, x/net/http2 without this tag hands HTTP/2 to
# net/http, which bypasses the frame tee and loses the h2 fingerprint.
ENV CGO_ENABLED=0 GOFLAGS="-mod=readonly -tags=http2legacy" GOWORK=off
WORKDIR /src
# The build context is the repository root: the licence files below are there.
COPY apps/api/go.mod apps/api/go.sum ./
RUN go mod download
COPY apps/api/ .
RUN GOOS=$TARGETOS GOARCH=$TARGETARCH CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X nazr/api/internal/version.Version=${VERSION}" -o /out/nazr ./cmd/nazr
# /licenses in the image: nazr's LICENSE and NOTICE (the NOTICE reproduces the
# BSD 3-Clause texts for JA4 and JA3), the ThumbmarkJS MIT notice, the licence
# of the Go distribution and of every Go module linked into the binary, and
# the licences of the npm packages bundled into the embedded widget.
COPY LICENSE NOTICE /out/licenses/
COPY packages/thumbmark/LICENSE.upstream /out/licenses/thumbmark/LICENSE.upstream
# Reads the module cache filled by "go mod download" above; no network. Fails
# when a linked module has no licence file.
RUN GOOS=$TARGETOS GOARCH=$TARGETARCH sh scripts/image-licenses.sh /out/nazr /out/licenses
# scripts/sync-widget.mjs copies the npm licences next to the widget assets.
# An image that embeds a widget must have them; one without a widget has none.
# go:embed takes every file under assets/, so any file there besides .gitkeep
# counts as a widget. The modes are set here because files copied from the
# build context keep the modes of the checkout, and the image runs as nonroot.
RUN set -eu; \
    if [ -n "$(find internal/widgetassets/assets -type f ! -name .gitkeep -print -quit)" ]; then \
        if [ -z "$(find internal/widgetassets/licenses -type f -print -quit 2>/dev/null)" ]; then \
            echo "the widget is synced but internal/widgetassets/licenses is empty: run 'pnpm --filter @nazr/api sync-widget' again" >&2; \
            exit 1; \
        fi; \
        cp -R internal/widgetassets/licenses /out/licenses/npm; \
    fi; \
    chmod -R u=rwX,go=rX /out/licenses; \
    test -s /out/licenses/LICENSE; \
    test -s /out/licenses/NOTICE; \
    test -s /out/licenses/thumbmark/LICENSE.upstream; \
    test -s /out/licenses/go/LICENSE
RUN mkdir -p /data

FROM gcr.io/distroless/static:nonroot@sha256:8ce6dd87e9823c5b48dcfb2c8604714ccb351ce59607327bcc4957448da279b5
# The release workflow sets the source label from the repository it runs in
# and repeats the licence expression; the values here are for images built
# any other way.
LABEL org.opencontainers.image.source="https://github.com/GeorgeIpsum/nazr" \
      org.opencontainers.image.licenses="GPL-3.0-only"
COPY --from=build /out/nazr /nazr
COPY --from=build /out/licenses /licenses
# Created nonroot-owned so a fresh named volume mounted here inherits it.
COPY --from=build --chown=65532:65532 /data /data
VOLUME /data
EXPOSE 443 80 9090
USER nonroot
ENTRYPOINT ["/nazr"]
CMD ["serve"]
