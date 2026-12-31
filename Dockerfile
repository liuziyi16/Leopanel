# Leopanel 多阶段构建：前端 Vite -> Go 单二进制（内嵌前端）
# 前端与 Go 编译都在 BUILDPLATFORM 上跑，Go 交叉编译到 TARGET 平台，
# 因此 buildx 多架构构建（linux/amd64 + linux/arm64）不需要 QEMU 模拟。
FROM --platform=$BUILDPLATFORM node:24-alpine AS web
WORKDIR /src/web
COPY web/package.json web/package-lock.json ./
RUN --mount=type=cache,target=/root/.npm npm ci --no-audit --no-fund
COPY web/ ./
# vite outDir 配置为 ../internal/webui/dist
RUN mkdir -p /src/internal/webui && npm run build

FROM --platform=$BUILDPLATFORM golang:1.23-alpine AS build
# ca-certificates / tzdata 是架构无关的数据文件，拷进运行镜像，
# 运行阶段就不需要 RUN apk，多架构构建全程免模拟。
RUN apk add --no-cache ca-certificates tzdata
WORKDIR /src
COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download
COPY . .
COPY --from=web /src/internal/webui/dist ./internal/webui/dist
ARG TARGETOS=linux
ARG TARGETARCH=amd64
# 版本注入：CI 传 VERSION=sha-<短SHA>（与镜像标签一致）、COMMIT=完整 SHA；
# 本地构建不传则 version=dev、commit 为空（/api/version 与 -v 显示 dev）。
ARG VERSION=dev
ARG COMMIT=
RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH \
    go build -trimpath -ldflags="-s -w -X main.version=$VERSION -X main.commit=$COMMIT" -o /leopanel ./cmd/leopanel

FROM alpine:3.20
COPY --from=build /etc/ssl/certs/ca-certificates.crt /etc/ssl/certs/ca-certificates.crt
COPY --from=build /usr/share/zoneinfo /usr/share/zoneinfo
COPY --from=build /leopanel /usr/local/bin/leopanel
ENV LEOPANEL_PORT=3003 LEOPANEL_DATA_DIR=/data TZ=Asia/Shanghai
VOLUME ["/data"]
EXPOSE 3003
# 与旧镜像一致的非 root uid（数据卷文件属主不变）；读 docker.sock 时
# 仍需 --group-add 0（socket 为 root:root 660）。
USER 10001:10001
ENTRYPOINT ["/usr/local/bin/leopanel"]
