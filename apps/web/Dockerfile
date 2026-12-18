# syntax=docker/dockerfile:1.7
# DeepWrite Web — Nuxt static SPA built with Node and served by nginx, which
# also reverse-proxies /api to the API service (same-origin cookies + SSE).
# Build context: repository root. Build: docker build -f apps/web/Dockerfile .

FROM node:24-alpine AS build
WORKDIR /app
ENV NUXT_TELEMETRY_DISABLED=1
COPY apps/web/package.json apps/web/package-lock.json ./
RUN npm ci
COPY apps/web/ ./
RUN npm run generate

FROM nginx:1.29-alpine
COPY deploy/nginx.conf /etc/nginx/conf.d/default.conf
COPY --from=build /app/.output/public /usr/share/nginx/html
EXPOSE 80
HEALTHCHECK --interval=15s --timeout=3s --start-period=10s --retries=5 \
  CMD wget -qO- http://127.0.0.1/healthz >/dev/null || exit 1
