FROM --platform=$BUILDPLATFORM node:24-alpine AS admin-build
ARG NODE_OPTIONS
WORKDIR /admin
COPY admin/package.json admin/package-lock.json ./
RUN npm ci
COPY admin/ ./
ARG BUILD_VERSION=dev
ENV VITE_BUILD_VERSION=$BUILD_VERSION
RUN npm run build

FROM nginx:1.30.8-alpine@sha256:8eb04fe3b385090e9aa02961f77398ad09b6bf33ab07f6669a5bb7acce22c0d3 AS runtime
ARG TARGETARCH
# Nginx остаётся в поддерживаемой ветке; обновляются уязвимые expat/pcre2.
# Keep the proxy on the same fixed curl floor as the frontend runtime image.
RUN --mount=type=bind,source=frontend/docker-security-alpine.sh,target=/tmp/meetspace-apk-security.sh \
    --mount=type=cache,id=meetspace-busybox-v324-${TARGETARCH},target=/var/cache/meetspace-busybox,sharing=locked \
    sh /tmp/meetspace-apk-security.sh \
    && apk add --no-cache 'curl>=8.23.0-r0' 'libcurl>=8.23.0-r0'
COPY --from=admin-build /admin/dist /usr/share/nginx/admin
COPY dockers/production/admin.conf.template /etc/meetspace/admin.conf.template
COPY dockers/production/25-admin-config.sh /docker-entrypoint.d/25-admin-config.sh
RUN chmod +x /docker-entrypoint.d/25-admin-config.sh
ENV ADMIN_ENABLED=false
EXPOSE 443 8081
