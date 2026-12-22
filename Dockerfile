# syntax=docker/dockerfile:1

FROM --platform=$BUILDPLATFORM node:24-bookworm-slim AS web
WORKDIR /src/web
COPY web/package.json web/package-lock.json ./
RUN npm ci
COPY web/ ./
RUN npm run build

FROM --platform=$BUILDPLATFORM golang:1.27-bookworm AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
COPY --from=web /src/web/dist ./web/dist
ARG TARGETOS TARGETARCH
RUN CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH go build -trimpath -ldflags="-s -w" -o /out/wapit .

FROM alpine:3.23
RUN apk add --no-cache ca-certificates \
    && addgroup -S wapit \
    && adduser -S -G wapit wapit \
    && install -d -o wapit -g wapit /data
COPY --from=build /out/wapit /usr/local/bin/wapit
ENV APP_HOST=0.0.0.0 APP_PORT=3030 WAPIT_DB=/data/wapit.db
USER wapit
VOLUME /data
EXPOSE 3030
HEALTHCHECK --interval=10s --timeout=5s CMD wget -q -O /dev/null "http://127.0.0.1:$APP_PORT/health"
ENTRYPOINT ["wapit"]
