FROM --platform=$BUILDPLATFORM golang:1.26.12-alpine3.24 AS build
ARG TARGETARCH
ARG GOMAXPROCS
ARG GOFLAGS
ARG GOGC
ARG GOMEMLIMIT
WORKDIR /src
COPY go.mod go.sum ./
RUN --mount=type=cache,id=meetspace-go126-modules-${TARGETARCH},target=/go/pkg/mod,sharing=locked \
    go mod download
COPY cmd/ ./cmd/
COPY internal/ ./internal/
COPY tools/ ./tools/
ARG BUILD_VERSION=dev
ARG BUILD_COMMIT=unknown
ARG BUILD_TIME=unknown
RUN --mount=type=cache,id=meetspace-go126-modules-${TARGETARCH},target=/go/pkg/mod,sharing=locked \
    --mount=type=cache,id=meetspace-go126-build-${TARGETARCH},target=/root/.cache/go-build,sharing=locked \
    CGO_ENABLED=0 GOOS=linux GOARCH=$TARGETARCH go build -trimpath \
    -ldflags "-s -w -X github.com/janickiy/meet-space/internal/buildinfo.Version=$BUILD_VERSION -X github.com/janickiy/meet-space/internal/buildinfo.Commit=$BUILD_COMMIT -X github.com/janickiy/meet-space/internal/buildinfo.BuildTime=$BUILD_TIME" \
    -o /bin/product-worker ./cmd/product-worker

FROM alpine:3.22 AS runtime
ARG TARGETARCH
# Refresh runtime libraries before packaging the background scheduler.
RUN --mount=type=bind,source=frontend/docker-security-alpine.sh,target=/tmp/meetspace-apk-security.sh \
    --mount=type=cache,id=meetspace-busybox-v322-${TARGETARCH},target=/var/cache/meetspace-busybox,sharing=locked \
    sh /tmp/meetspace-apk-security.sh
RUN apk add --no-cache ca-certificates && addgroup -S app && adduser -S app -G app
WORKDIR /app
COPY --from=build /bin/product-worker /app/product-worker
COPY database/migrations /app/database/migrations
USER app
EXPOSE 8092
ENTRYPOINT ["/app/product-worker"]
