# syntax=docker/dockerfile:1.7
# DeepWrite API — static Go binary on a small Alpine runtime.
# Build context: repository root. Build: docker build -f apps/api/Dockerfile .

FROM golang:1.27-alpine AS build
ARG GOPROXY=https://proxy.golang.org,direct
ENV GOPROXY=${GOPROXY} CGO_ENABLED=0 GOOS=linux
WORKDIR /src
RUN apk add --no-cache ca-certificates tzdata
COPY apps/api/go.mod apps/api/go.sum ./
RUN go mod download
COPY apps/api/ ./
RUN go build -trimpath -ldflags="-s -w" -o /out/deepwrite-api ./cmd/api

FROM alpine:3.22
RUN apk add --no-cache ca-certificates tzdata wget \
    && addgroup -S deepwrite && adduser -S -G deepwrite deepwrite
WORKDIR /app
COPY --from=build /out/deepwrite-api /app/deepwrite-api
RUN mkdir -p /app/.data/storage && chown -R deepwrite:deepwrite /app
USER deepwrite
EXPOSE 8080
ENV APP_ENV=production
HEALTHCHECK --interval=15s --timeout=3s --start-period=20s --retries=5 \
  CMD wget -qO- http://127.0.0.1:8080/healthz >/dev/null || exit 1
ENTRYPOINT ["/app/deepwrite-api"]
