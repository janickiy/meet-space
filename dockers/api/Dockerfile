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
    printf '%s' "$BUILD_VERSION" | grep -Eq '^[A-Za-z0-9][A-Za-z0-9._+-]{0,63}$' \
    && CGO_ENABLED=0 GOOS=linux GOARCH=$TARGETARCH go build \
      -trimpath -ldflags "-s -w -X github.com/janickiy/meet-space/internal/buildinfo.Version=$BUILD_VERSION -X github.com/janickiy/meet-space/internal/buildinfo.Commit=$BUILD_COMMIT -X github.com/janickiy/meet-space/internal/buildinfo.BuildTime=$BUILD_TIME" \
      -o /bin/go-recorder ./cmd/api \
    && CGO_ENABLED=0 GOOS=linux GOARCH=$TARGETARCH go build -trimpath \
      -ldflags "-s -w -X github.com/janickiy/meet-space/internal/buildinfo.Version=$BUILD_VERSION -X github.com/janickiy/meet-space/internal/buildinfo.Commit=$BUILD_COMMIT -X github.com/janickiy/meet-space/internal/buildinfo.BuildTime=$BUILD_TIME" \
      -o /bin/recorder-migrate ./cmd/main \
    && CGO_ENABLED=0 GOOS=linux GOARCH=$TARGETARCH go build -trimpath -ldflags "-s -w" -o /bin/object-backup ./tools/object-backup \
    && CGO_ENABLED=0 GOOS=linux GOARCH=$TARGETARCH go build -trimpath -ldflags "-s -w" -o /bin/meetspace-admin ./cmd/admin

FROM alpine:3.22 AS runtime
ARG TARGETARCH

RUN --mount=type=bind,source=frontend/docker-security-alpine.sh,target=/tmp/meetspace-apk-security.sh \
    --mount=type=cache,id=meetspace-busybox-v322-${TARGETARCH},target=/var/cache/meetspace-busybox,sharing=locked \
    sh /tmp/meetspace-apk-security.sh
RUN apk add --no-cache ca-certificates && addgroup -S app && adduser -S app -G app
WORKDIR /app

COPY --from=build /bin/go-recorder /app/go-recorder
COPY --from=build /bin/recorder-migrate /app/recorder-migrate
COPY --from=build /bin/object-backup /app/object-backup
COPY --from=build /bin/meetspace-admin /app/meetspace-admin
COPY database/migrations /app/database/migrations

USER app
EXPOSE 8085 8082

ENTRYPOINT ["/app/go-recorder"]

FROM golang:1.26.12-alpine3.24 AS debug

RUN apk add --no-cache ca-certificates git \
	&& go install github.com/go-delve/delve/cmd/dlv@latest

WORKDIR /src

COPY go.mod go.sum ./
RUN go mod download

COPY . .
RUN CGO_ENABLED=0 GOOS=linux go build -gcflags="all=-N -l" -o /app/go-recorder-debug ./cmd/api

EXPOSE 8085 2345

ENTRYPOINT ["/go/bin/dlv", "--listen=:2345", "--headless=true", "--api-version=2", "--accept-multiclient", "exec", "/app/go-recorder-debug", "--continue"]
