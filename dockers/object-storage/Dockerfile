FROM scratch AS seaweedfs-source
ADD --checksum=sha256:93199495e93a981451d1fefecb5aa71e12aa1692093eed2338bbfe7f08960bfb https://codeload.github.com/seaweedfs/seaweedfs/tar.gz/refs/tags/4.48 /seaweedfs.tar.gz

# Rebuild the same upstream release with patched Go, HTTP/2, JWK parsing and compression dependencies.
FROM --platform=$BUILDPLATFORM golang:1.26.12-alpine3.24@sha256:331a6c8bb44067c328e5bf9b1dece056b1583432ece8f14fd160166c12fc98ef AS build
ENV GOTOOLCHAIN=local
ARG GOMAXPROCS
ARG GOFLAGS
ARG GOGC
ARG GOMEMLIMIT
COPY --from=seaweedfs-source /seaweedfs.tar.gz /tmp/seaweedfs.tar.gz
RUN echo "93199495e93a981451d1fefecb5aa71e12aa1692093eed2338bbfe7f08960bfb  /tmp/seaweedfs.tar.gz" | sha256sum -c - \
    && mkdir /src && tar -xzf /tmp/seaweedfs.tar.gz -C /src --strip-components=1 \
    && rm /tmp/seaweedfs.tar.gz
WORKDIR /src
ARG TARGETARCH
RUN --mount=type=cache,id=meetspace-seaweedfs-modules,target=/go/pkg/mod \
    --mount=type=cache,id=meetspace-seaweedfs-build,target=/root/.cache/go-build \
    go get golang.org/x/net@v0.64.0 github.com/go-jose/go-jose/v4@v4.1.9 github.com/klauspost/compress@v1.20.2 \
    && CGO_ENABLED=0 GOOS=linux GOARCH=$TARGETARCH go build -trimpath \
        -ldflags "-s -w -X github.com/seaweedfs/seaweedfs/weed/util/version.COMMIT=530be3e37" \
        -o /out/weed ./weed \
    && go mod verify

# Preserve upstream runtime assets while excluding the vulnerable old binary
# from every layer of the final image, not just hiding it behind a new layer.
FROM chrislusf/seaweedfs:4.48@sha256:4e61d15fd35994cb1e43e1e553dff106794841fd9a99ade2fc8c8bfce4d7872d AS runtime-base
ARG TARGETARCH
RUN --mount=type=bind,source=frontend/docker-security-alpine.sh,target=/tmp/meetspace-apk-security.sh \
    --mount=type=cache,id=meetspace-busybox-v324-${TARGETARCH},target=/var/cache/meetspace-busybox,sharing=locked \
    sh /tmp/meetspace-apk-security.sh && rm /usr/bin/weed

FROM scratch AS runtime
COPY --from=runtime-base / /
COPY --from=build /out/weed /usr/bin/weed
COPY --from=build /src/LICENSE /usr/share/licenses/seaweedfs/LICENSE
ENV PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin
WORKDIR /data
VOLUME /data
COPY dockers/object-storage/entrypoint.sh /usr/local/bin/recorder-object-storage
RUN chmod 755 /usr/local/bin/recorder-object-storage && chown -R 1000:1000 /data
USER 1000:1000
ENTRYPOINT ["/usr/local/bin/recorder-object-storage"]
