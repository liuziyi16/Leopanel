# Leopanel 多阶段构建：前端 Vite -> Go 单二进制（内嵌前端）
FROM node:24-alpine AS web
WORKDIR /src/web
COPY web/package.json web/package-lock.json* ./
RUN npm install --no-audit --no-fund
COPY web/ ./
# vite outDir 配置为 ../internal/webui/dist
RUN mkdir -p /src/internal/webui && npm run build

FROM golang:1.23-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
COPY --from=web /src/internal/webui/dist ./internal/webui/dist
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /leopanel ./cmd/leopanel

FROM alpine:3.20
RUN apk add --no-cache ca-certificates tzdata && adduser -D -u 10001 leopanel
COPY --from=build /leopanel /usr/local/bin/leopanel
ENV LEOPANEL_PORT=3003 LEOPANEL_DATA_DIR=/data TZ=Asia/Shanghai
VOLUME ["/data"]
EXPOSE 3003
USER leopanel
ENTRYPOINT ["/usr/local/bin/leopanel"]
