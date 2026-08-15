# 多阶段构建：前端 React → Go 网关编译 → 精简运行镜像。
# 前端产物会输出到 internal/api/webui/dist 并被 go:embed 打进二进制。

# ---------- 阶段 1：构建前端 ----------
FROM node:22-alpine AS web
ARG NPM_REGISTRY=https://registry.npmmirror.com
WORKDIR /src
COPY web/package.json web/package-lock.json ./web/
RUN cd web && npm ci --registry=$NPM_REGISTRY
COPY web ./web
RUN cd web && npm run build

# ---------- 阶段 2：编译 Go 网关（静态链接，便于放进精简镜像） ----------
FROM golang:1.26-alpine AS build
ARG GOPROXY=https://goproxy.cn,direct
WORKDIR /src
COPY go.mod go.sum ./
RUN GOPROXY=$GOPROXY go mod download
COPY . .
COPY --from=web /src/internal/api/webui/dist ./internal/api/webui/dist
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/fs-gateway ./cmd/gateway

# ---------- 阶段 3：运行镜像 ----------
FROM alpine:3.21
RUN apk add --no-cache ca-certificates tzdata
WORKDIR /app
COPY --from=build /out/fs-gateway /app/fs-gateway
COPY configs/config.docker.yaml /app/config.yaml
RUN mkdir -p /app/data
EXPOSE 8080
VOLUME ["/app/data"]
ENV TZ=Asia/Shanghai
HEALTHCHECK --interval=30s --timeout=5s --start-period=10s --retries=3 \
  CMD wget -q -O /dev/null http://127.0.0.1:8080/healthz || exit 1
ENTRYPOINT ["/app/fs-gateway"]
CMD ["-config", "/app/config.yaml"]
