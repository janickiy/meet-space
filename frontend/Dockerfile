FROM --platform=$BUILDPLATFORM node:24.24.0-alpine@sha256:deb5d6677935319519001805859a80efb24b45a7e9e291f574809f3b938eba6f AS build
ARG NODE_OPTIONS
WORKDIR /app
COPY package.json package-lock.json ./
RUN npm ci
COPY index.html tsconfig.json vite.config.ts build-metadata.ts ./
COPY src ./src
COPY public ./public
COPY scripts/prerender-public.mjs ./scripts/prerender-public.mjs
ARG BUILD_VERSION=dev
ARG BUILD_COMMIT=unknown
ARG BUILD_TIME=unknown
ARG CLIENT_TELEMETRY_ENABLED=false
ARG PRODUCT_NAME=MeetSpace
ARG PUBLIC_SITE_URL=https://meeting.janickiy.com
ENV VITE_PRODUCT_NAME=$PRODUCT_NAME
ENV VITE_PUBLIC_SITE_URL=$PUBLIC_SITE_URL
ENV VITE_BUILD_VERSION=$BUILD_VERSION VITE_BUILD_COMMIT=$BUILD_COMMIT VITE_BUILD_TIME=$BUILD_TIME VITE_CLIENT_TELEMETRY_ENABLED=$CLIENT_TELEMETRY_ENABLED
RUN npm run build

FROM nginx:1.30.9-alpine@sha256:83cc137be6094da4a311e2882a048eb15d463ff06250f4c05dd611d27468bdce AS runtime
ARG TARGETARCH
# Исправления системных библиотек устанавливаются до фиксации digest готового образа.
# Enforce the security floor even when an older package-upgrade layer was cached.
RUN --mount=type=bind,source=docker-security-alpine.sh,target=/tmp/meetspace-apk-security.sh \
    --mount=type=cache,id=meetspace-busybox-v324-${TARGETARCH},target=/var/cache/meetspace-busybox,sharing=locked \
    sh /tmp/meetspace-apk-security.sh \
    && apk add --no-cache 'curl>=8.23.0-r0' 'libcurl>=8.23.0-r0'
COPY nginx.conf.template /etc/nginx/templates/default.conf.template
COPY 15-csp-origins.envsh /docker-entrypoint.d/15-csp-origins.envsh
RUN chmod +x /docker-entrypoint.d/15-csp-origins.envsh
COPY --from=build /app/dist /usr/share/nginx/html
ENV API_UPSTREAM=api:8085
ENV APP_ENV=production
EXPOSE 8080
HEALTHCHECK --interval=10s --timeout=3s --start-period=5s --retries=3 CMD wget -q -O /dev/null http://127.0.0.1:8080/healthz || exit 1
