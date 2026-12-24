FROM scratch AS seaweedfs-source
ADD --checksum=sha256:4d822154500c2cea95d2a8289e18bba8470e0cb1f8b5b8f698976e0e3a18dfea https://codeload.github.com/seaweedfs/seaweedfs/tar.gz/refs/tags/4.59 /seaweedfs.tar.gz

# Rebuild the same upstream release with patched Go, HTTP/2, JWK parsing and compression dependencies.
FROM --platform=$BUILDPLATFORM golang:1.27.5-alpine3.24@sha256:73ccbb50bd7aee45389a12248d61e76f144a841429551fd6208201b535b09868 AS build
ENV GOTOOLCHAIN=local
ARG GOMAXPROCS
ARG GOFLAGS
ARG GOGC
ARG GOMEMLIMIT
COPY --from=seaweedfs-source /seaweedfs.tar.gz /tmp/seaweedfs.tar.gz
RUN echo "4d822154500c2cea95d2a8289e18bba8470e0cb1f8b5b8f698976e0e3a18dfea  /tmp/seaweedfs.tar.gz" | sha256sum -c - \
    && mkdir /src && tar -xzf /tmp/seaweedfs.tar.gz -C /src --strip-components=1 \
    && rm /tmp/seaweedfs.tar.gz
WORKDIR /src
ARG TARGETARCH
RUN --mount=type=cache,id=meetspace-seaweedfs-modules,target=/go/pkg/mod \
    --mount=type=cache,id=meetspace-seaweedfs-build,target=/root/.cache/go-build \
    go get golang.org/x/net@v0.65.0 github.com/go-jose/go-jose/v4@v4.1.9 github.com/klauspost/compress@v1.20.5 \
    && CGO_ENABLED=0 GOOS=linux GOARCH=$TARGETARCH go build -trimpath \
        -ldflags "-s -w -X github.com/seaweedfs/seaweedfs/weed/util/version.COMMIT=60e76eee9" \
        -o /out/weed ./weed \
    && go mod verify

# MeetSpace runs only the rebuilt weed mini. Keep upstream assets, excluding
# the precompiled Go binaries from every layer of the final image.
FROM chrislusf/seaweedfs:4.59@sha256:99e4fa17c0e5e449e75faa67957a6216b4c342f9c5ab868474c25d5f028c3aef AS runtime-base
ARG TARGETARCH
RUN --mount=type=bind,source=frontend/docker-security-alpine.sh,target=/tmp/meetspace-apk-security.sh \
    --mount=type=cache,id=meetspace-busybox-v325-${TARGETARCH},target=/var/cache/meetspace-busybox,sharing=locked \
    sh /tmp/meetspace-apk-security.sh \
    && rm /usr/bin/weed \
    && rm -f /usr/bin/weed-volume /usr/bin/weed-worker /usr/bin/weed-vector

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
