# GuiCang-OMS（归藏）· 云存储文件服务

一个用 Go 写的对象存储网关，一套服务同时对接七牛云 Kodo、阿里云 OSS、腾讯云 COS（后续可扩展 S3 等），对外提供统一的 REST JSON API。Python、Go、PHP 等任何语言都能通过 HTTP 直接调用；自带分片上传与断点续传；管理后台用 React + Ant Design 编写，构建产物直接嵌入 Go 二进制，最终只有一个可执行文件。

文件默认完全私密。下载必须经过网关的 HMAC-SHA256 签名（带有效期，可绑定客户端 IP），网关再向云厂商换取短时有效的私有签名地址并 302 跳转，文件内容不经过网关内存，所以带宽和内存占用都很省。

## 它能做什么

- **多服务商挂载**：一个网关同时配置多家云厂商，用 `服务商名/bucket名` 定位；一个服务商下可以挂多个 bucket，不同服务商的 bucket 重名也不冲突。
- **文件完全私密**：bucket 默认私有，所有下载地址都带网关签名与有效期，不暴露任何公网直链。
- **断点续传**：分片上传（默认 8 MiB 一片），分片落盘，网关重启后还能续传，重传自动跳过已传的分片。
- **像 Windows 一样管理文件**：目录式浏览（面包屑、上一级）、按后缀识别图标、图片/视频/音频在线预览、文件夹递归删除/复制/移动、右键看属性。
- **后台免重启改配置**：服务商和 bucket 在管理后台直接增删改，校验通过后立即生效并写入 `data/config.json`。
- **高并发低内存**：上传下载全程流式，大文件不进网关内存；单二进制部署。

## 架构

```
管理后台 (React, /admin) ──► 网关 (Go) ──► 云厂商 SDK ──► 七牛 / 阿里 / 腾讯 / memory
任意语言客户端 (Python/Go/PHP) ──► HTTP API ──► 网关 ──► 302 跳转云厂商私有 URL，客户端直连下载
```

网关本身只做三件事：鉴权、把请求路由到对应的服务商、给下载地址签名。真正的数据流发生在客户端和云厂商之间，所以网关很薄，适合长期跑在云主机上。

## 快速开始

环境要求：Go 1.24+（`go.mod` 声明 1.26.5，建议装新版本）；Node.js 18+（只在构建前端时需要）；对接真实云厂商时需要对应的 AccessKey / SecretKey。

### 先跑一个 Demo（不需要任何配置）

```bash
./run-demo.sh
```

等价于 `go run ./cmd/gateway -demo`。启动后终端会打印访问地址和 Admin Token，例如：

```
INFO demo mode url=http://127.0.0.1:8080/admin admin_token=49658bbe6902ff42 bucket=demo
```

打开 `http://127.0.0.1:8080/admin`，用打印的 Token 登录。Demo 模式用的是内存存储，重启数据就没了；登录后可以直接在「服务商管理」页填写真实云厂商密钥添加服务商，保存立即生效。

### 正式模式

```bash
# 1. 复制配置模板（密钥建议用环境变量注入，见下文）
cp configs/config.example.yaml config.yaml

# 2. 构建前端（首次或前端有改动时必须执行，产物会被 go:embed 打进 Go 二进制）
cd web && npm install && npm run build && cd ..

# 3. 启动
FILESERVICE_APP_SECRET=your-random-secret \
FILESERVICE_ADMIN_TOKEN=your-admin-token \
go run ./cmd/gateway -config config.yaml

# 4. 健康检查
curl http://127.0.0.1:8080/healthz
```

> 前端改动后必须重新 `npm run build` 再重新 `go build`，否则页面不会变化。

## 配置

配置有两个来源，后台写入的配置优先于 YAML：

| 来源 | 位置 | 说明 |
| --- | --- | --- |
| YAML | `config.yaml`（或 `-config` 指定） | 部署时固化的配置，密钥可用环境变量覆盖 |
| 后台配置 | `data/config.json`（`server.config_store` 指定） | 「服务商管理」页写入，立即生效，无需重启 |

完整的字段说明见 `configs/config.example.yaml`（带注释），这里只列关键点：

- `auth.app_secret` 是下载链接的签名密钥，上线前必须改掉；
- `auth.admin_username` / `auth.admin_password` 是后台登录账号；`auth.admin_token` 是管理接口的静态 Bearer Token，也是未配置密码时的登录回退；**admin_token 只进管理接口，文件接口只认 `sk_xxx` 接入密钥**；
- `auth.bind_ip: true` 后签名会绑定客户端 IP，适合防盗链；
- provider 的密钥用环境变量注入，避免写进文件：`QINIU_ACCESS_KEY`、`QINIU_SECRET_KEY`、`ALIYUN_*`、`TENCENT_*`（规则是 `<服务商名大写，- 换 _>_ACCESS_KEY` 这种形式）。

各家云厂商的要点：

- **七牛 Kodo**：区域 `z0` 华东、`z1` 华北、`z2` 华南、`cn-east-2` 华东浙江2、`na0` 北美、`as0` 新加坡。**私有桶必须配置下载域名**（`buckets[].domain`），后台拉取 bucket 列表时会自动带出 `<bucket>.s3.<区域>.qiniucs.com` 测试域名。
- **阿里 OSS**：区域如 `oss-cn-hangzhou`；可以配 `endpoint` 或 `custom_domain`（CNAME），不配就自动用默认端点签名。
- **腾讯 COS**：凭据是 SecretId/SecretKey（`secret_id` 或 `access_key` 别名）；**bucket 名要带 AppId 后缀**，例如 `example-1250000000`。
- **memory**：本地测试用的内存实现，不需要任何密钥。

## 鉴权与安全

| 层 | 机制 | 说明 |
| --- | --- | --- |
| 后台登录 | `POST /api/v1/admin/login` | 用户名密码换会话 Token（有效期 `admin_session_ttl`），**只用于管理后台**，文件接口一律不认 |
| 管理接口 | `Authorization: Bearer <admin_token>` | 静态 Token（或登录会话 Token），仅管理接口使用，常量时间比较 |
| 接入密钥 | `Authorization: Bearer <sk_xxx>` | **文件接口唯一鉴权方式**。后台签发的 App Key 绑定 bucket + 权限，供外部系统调用上传 / 下载 / 管理 |
| 私密下载 | `exp` + `sig` 查询参数 | 网关对资源路径做 HMAC-SHA256 签名，过期 / 被篡改 / IP 不匹配（开了 `bind_ip`）都会拒绝 |

> 一句话区分：**登录用户名密码 = 进后台管理页**；**接入密钥（`sk_xxx`）= 调文件接口**。上传、下载、删除、列表等文件类接口只认 `sk_xxx`，传登录 Token 会被直接 401 拒绝。后台管理页登录后拿到内置的管理密钥，同样走 `sk_xxx` 鉴权访问文件接口。

签名逻辑在 `internal/auth/signer.go`：`sig = HMAC-SHA256(secret, "<resource>\n<exp>\n<clientIP>")`，其中 resource 是实际请求的 `/api/v1/files/{bucket}/{key}` 路径。旧版 `/api/v1/files/{provider}/{bucket}/{key}` 路径仍兼容，签名也会保持原始路径形状。网关校验通过后，向云厂商换取有效期只有 `upstream_ttl` 的私有地址再 302 跳转，云厂商侧不暴露任何公网可访问的地址。

## API

接口定义比较稳定，日常对接看 `docs/API.md`（每个接口的请求/响应示例），机器可读规范在 `docs/openapi.yaml`（可导入 Apifox / Postman）。

统一约定：Base URL 是 `http://<host>:8080`；**管理接口**带 `Authorization: Bearer <admin_token>` 或登录会话 Token，**文件接口**一律带 `Authorization: Bearer <sk_xxx>` 接入密钥；请求响应都是 JSON（上传除外），错误长这样 `{"error": "..."}`；**bucket 是系统内全局唯一的名称**（建议 `服务商-真实桶名`，如 `qiniu-agent-resume`），服务商在网关内部解析，上游不需要知道底层是七牛 / 阿里 / 腾讯；key 支持任意层级路径。标准路径只含全局 Bucket 名，不再包含服务商。

| 方法 | 路径 | 鉴权 | 用途 |
| --- | --- | --- | --- |
| `GET` | `/healthz` | 无 | 健康检查 |
| `POST` | `/api/v1/admin/login` | 无 | 后台登录 |
| `GET` | `/api/v1/buckets` | admin | 已配置 bucket 列表 |
| `GET` | `/api/v1/my/buckets` | 接入密钥·读 | 当前密钥可访问的 bucket 列表及权限（接入系统发现用） |
| `GET` | `/api/v1/providers/{provider}/buckets` | admin | 拉取云厂商账号下的真实 bucket 列表 |
| `GET` | `/api/v1/admin/config` | admin | 读取当前服务商 / bucket 配置 |
| `PUT` | `/api/v1/admin/config` | admin | 原子替换并持久化配置 |
| `GET` | `/api/v1/buckets/{bucket}/files` | 接入密钥·读 | 文件 / 文件夹列表（前缀 + 分页） |
| `PUT` / `POST` | `/api/v1/files/{bucket}/{key}` | 接入密钥·写 | 直传（原始字节流 / multipart） |
| `GET` | `/api/v1/meta/{bucket}/{key}` | 接入密钥·读 | 元数据 |
| `GET` | `/api/v1/url/{bucket}/{key}` | 接入密钥·读 | 生成网关签名下载链接 |
| `GET` | `/api/v1/files/{bucket}/{key}` | 签名 | 私密下载（302 → 云厂商短时 URL） |
| `GET` | `/api/v1/relay/{bucket}/{key}` | 接入密钥·读 | 网关中转流式下载（支持 Range） |
| `DELETE` | `/api/v1/files/{bucket}/{key}` | 接入密钥·删 | 删除；key 以 `/` 结尾则递归删文件夹 |
| `POST` | `/api/v1/upload-tokens` | 接入密钥·写 | 生成云厂商直传凭证 |
| `POST` | `/api/v1/upload/sessions` | 接入密钥·写 | 创建分片上传会话 |
| `GET` | `/api/v1/upload/sessions/{id}` | 接入密钥·写 | 查询已传分片（续传进度） |
| `PUT` | `/api/v1/upload/sessions/{id}/chunks/{index}` | 接入密钥·写 | 上传分片 |
| `POST` | `/api/v1/upload/sessions/{id}/complete` | 接入密钥·写 | 合并分片写入云端 |
| `DELETE` | `/api/v1/upload/sessions/{id}` | 接入密钥·写 | 中止并清理会话 |
| `PUT` | `/api/v1/folders/{bucket}/{key}` | 接入密钥·写 | 创建空文件夹 |
| `POST` | `/api/v1/ops/copy` / `/api/v1/ops/move` | 接入密钥·管理 | 复制 / 移动（可跨 bucket） |
| `GET` | `/api/v1/admin/keys` | admin | 接入密钥列表 |
| `POST` | `/api/v1/admin/keys` | admin | 新建接入密钥（同步生效） |
| `GET` | `/api/v1/admin/keys/{id}/secret` | admin | 查看已签发密钥的明文（仅新版密钥） |
| `PUT` | `/api/v1/admin/keys/{id}` | admin | 编辑密钥（改名 / 启停 / 改授权） |
| `DELETE` | `/api/v1/admin/keys/{id}` | admin | 删除密钥 |

错误码：`400` 参数校验失败；`401` Token 无效；`403` 签名过期 / 不匹配 / IP 不匹配；`404` 对象或 bucket 不存在；`409` 目标已存在或会话未完成；`501` 该服务商不支持此操作；`503` 功能未启用。

## 接入密钥（App Key）

文件接口的唯一鉴权方式就是接入密钥。后台「接入密钥」页为外部系统签发受控密钥（`sk_xxx`），解决"别的系统怎么调用文件接口"的问题：外部系统不需要拿到 Admin Token 或登录密码，而是用

```
Authorization: Bearer sk_xxxxxxxx
```

调用文件接口，权限被限制在这把密钥绑定的全局唯一 Bucket 和操作内：

- 权限点：`read`（列表 / 元数据 / 下载 / 签名链接）、`write`（上传 / 建目录 / 直传凭证 / 分片会话）、`delete`（删除）、`manage`（复制 / 移动，隐含以上全部）；
- 每把密钥可绑定多个 bucket，也可设过期时间、随时停用或删除；
- 新密钥创建成功后立即进入内存索引，不需要缓存刷新或等待；创建后的下一次文件请求即可使用；
- 新密钥同时保存明文和 SHA-256 哈希，管理员可在后台「接入密钥」页随时查看，鉴权仍以哈希索引为准；
- 密钥持久化在 `server.keys_store` 指定的文件（默认 `data/appkeys.json`）。该文件包含可直接使用的 Bearer 凭证，服务会将其权限收紧为 `0600`，不要提交到版本库或放进公开备份；
- 升级前创建的旧密钥只保存了不可逆哈希，仍可继续鉴权，但无法还原明文；需要查看明文时请新建一把密钥替换。

示例（用一把只读密钥列文件）：

```bash
curl -H "Authorization: Bearer sk_xxxx" \
  "http://127.0.0.1:8080/api/v1/buckets/agent-resume/files?prefix=docs/"
```

**发现可访问的 bucket**：接入系统启动时调用 `/api/v1/my/buckets` 就能拿到这把密钥被授权的 bucket 及权限，
不需要管理后台权限即可选择要操作的 bucket：

```bash
curl -H "Authorization: Bearer sk_xxxx" http://127.0.0.1:8080/api/v1/my/buckets
# {"buckets":[{"name":"qiniu-agent-resume","provider":"qiniu","domain":"...","private":true,"perms":["read","write"]}]}
```

## 分片上传与断点续传

```
客户端                        网关                            云端
  │─ POST /upload/sessions ─► │  创建会话，返回已传分片列表
  │─ PUT  /sessions/{id}/chunks/0 ─► │  逐片上传（落盘 + SHA-256）
  │─ PUT  /sessions/{id}/chunks/1 ─► │
  │         …… 网络断了 ……          │
  │─ GET  /sessions/{id} ────► │  断点续传：查已传分片
  │─ PUT  /sessions/{id}/chunks/2 ─► │  只传缺失的分片
  │─ POST /sessions/{id}/complete ─► │  流式合并 → Provider.Put
```

一些约定（代码在 `internal/upload/store.go` 和 `internal/api/chunked.go`）：

- 分片大小默认 8 MiB，合法范围 1 MiB ~ 512 MiB，分片数由 `total_size / chunk_size` 算出；
- 分片和会话元数据都落盘（`server.upload_dir`），网关重启后 `GET /sessions/{id}` 依然能查到进度；
- 客户端把 `session_id` 存本地（前端存 localStorage），下次上传带上就能复用会话；
- 上传过程中客户端会定期查一次会话刷新已传分片，自动跳过；
- `complete` 失败会保留会话，客户端可以直接重试；
- `storage_type` 在创建会话时指定，完成时透传给云厂商。

## 存储类型

网关统一用四种存储类型，各厂商的实现会自动做映射：

| 网关标识 | 七牛 Kodo | 阿里 OSS | 腾讯 COS |
| --- | --- | --- | --- |
| `standard` | 0 标准 | Standard | STANDARD |
| `infrequent` | 1 低频 | IA | STANDARD_IA |
| `archive` | 2 归档 | Archive | ARCHIVE |
| `deep_archive` | 3 深度归档 | ColdArchive | DEEP_ARCHIVE |

分片上传和直传凭证（`/api/v1/upload-tokens`）都支持指定存储类型；普通直传（PUT/POST）目前不透传。

## 各厂商支持情况

| 能力 | 七牛 | 阿里 | 腾讯 | memory |
| --- | --- | --- | --- | --- |
| 读写删 / 列表 / 元数据 | ✅ | ✅ | ✅ | ✅ |
| 复制 / 移动 | ✅ | ✅ | ✅ | ✅ |
| 目录视图（Delimiter） | ✅ | ✅ | ✅ | ✅ |
| 私有签名下载 | ✅ | ✅ | ✅ | ✅ |
| 直传凭证 | ✅ | ✅ | ✅ | ✅ |
| 账号 bucket 自动发现 | ✅ | ✅ | ✅ | ❌ |
| 自定义下载域名 | ✅ | ✅ | ✅ | ✅ |
| 同云内网端点 | SDK 就近 | ✅ | ✅ | — |

实现分别在 `internal/provider/qiniu`、`internal/provider/aliyun`、`internal/provider/tencent`、`internal/provider/memory`。

## 管理后台

前端是独立的 React 工程（`web/`），Vite + React 18 + TypeScript + Ant Design 5，Hash 路由。

```bash
cd web
npm install
npm run dev      # 开发模式：http://localhost:5173，/api 代理到 127.0.0.1:8080
npm run build    # 产物输出到 internal/api/webui/dist，随 Go 二进制发布
```

页面一览：

- 「Buckets」：已配置 bucket 的入口，点进去就是文件管理；
- 「文件管理」：目录浏览、搜索、滚动加载、上传弹窗（可选存储类型）、右键属性、预览、复制 / 移动 / 重命名、删除；
- 「服务商管理」：增删改服务商与 bucket，保存立即生效；
- 「直传凭证」：给公网上传用的云厂商直传凭证。

前端代码按职责拆开，页面不堆大文件：

| 目录 | 内容 |
| --- | --- |
| `web/src/api/` | HTTP 客户端封装（`client.ts`）、分片上传客户端（`upload.ts`） |
| `web/src/pages/` | 路由页面：登录、bucket 列表、文件管理、服务商管理、直传凭证 |
| `web/src/components/` | 可复用组件：后台布局、上传队列、上传/预览/属性/复制移动/新建文件夹弹窗、图片缩略图、服务商/Bucket 表单弹窗 |
| `web/src/lib/` | 纯逻辑：文件类型与图标元数据（`fileMeta.ts`）、行操作菜单（`fileActions.tsx`）、服务商元数据与 Region 列表（`providerMeta.ts`） |

## 项目结构

```
cmd/gateway/                # 启动入口：-config / -demo，优雅退出
configs/config.example.yaml # 完整示例配置（带注释）
internal/api/               # HTTP 网关层：路由、handler、分片上传、后台配置、中间件
internal/app/               # 装配层：YAML 配置 → Provider 实例 → Registry → Server
internal/auth/signer.go     # 下载 URL 签名与校验（exp / sig / bind_ip）
internal/config/            # 配置模型、默认值、加载、环境变量覆盖、校验
internal/provider/          # 存储抽象：Provider 接口、Registry、qiniu/aliyun/tencent/memory
internal/upload/            # 分片会话落盘存储（断点续传）
examples/                   # Python / Go / PHP 调用示例（直接导入 sdk/ 包）
sdk/                        # 官方 SDK：python/、go/、php/
web/                        # React 管理后台源码
```

## 多语言 SDK

官方 SDK 在 `sdk/` 下，直接导入就能用：直传、分片断点续传、签名下载、云厂商直传凭证、文件管理，方法名三语对齐（`upload` / `Upload` / `upload`）。使用说明见 `sdk/README.md`。

```bash
# Python（仅标准库，3.7+）
pip install -e ./sdk/python

# Go（仅标准库，1.22+；发布后按实际仓库地址改 sdk/go/go.mod 的 module 路径）
cd sdk/go && go build ./...

# PHP（curl + json，7.4+）
composer install --working-dir=sdk/php
```

## 测试

```bash
go build ./...
go vet ./...
go test ./...

# 前端类型检查
cd web && npx tsc --noEmit
```

测试覆盖了签名校验（篡改 / 过期）、中文 key 的 URL 编解码、分片会话（进度 / 续传 / 恢复）、复制移动递归、配置校验、七牛下载签名等。

## 部署

### Docker（推荐）

项目自带多阶段 Dockerfile（前端构建 → Go 编译 → 精简运行镜像），一条命令就能跑：

```bash
docker compose up -d --build
```

启动后访问 `http://127.0.0.1:8080/admin`。不想用 compose 也可以纯 docker 命令：

```bash
docker build -t guicang-oms .
docker run -d --name guicang-oms -p 8080:8080 \
  -v "$PWD/data:/app/data" \
  -e FILESERVICE_APP_SECRET=your-secret \
  -e FILESERVICE_ADMIN_PASSWORD=your-password \
  -e FILESERVICE_ADMIN_TOKEN=your-token \
  guicang-oms
```

发布后的镜像由 GitHub Actions 自动构建（**仅打 `v*` tag 触发**，支持 amd64 / arm64）：
默认发布到 ghcr.io，在仓库 Settings → Secrets 配置 `DOCKERHUB_USERNAME` / `DOCKERHUB_TOKEN` 后还会同步发布到
Docker Hub。线上直接拉取运行：

```bash
docker pull ghcr.io/teddymail/guicang-oms:latest
docker run -d --name guicang-oms -p 8080:8080 \
  -v "$PWD/data:/app/data" \
  -e FILESERVICE_APP_SECRET=your-secret \
  -e FILESERVICE_ADMIN_PASSWORD=your-password \
  ghcr.io/teddymail/guicang-oms:latest
```

几个要点：

- 后台配置（`data/config.json`）、分片上传会话都写在容器里的 `/app/data`，**务必挂载持久卷**，否则容器重建数据就没了；
- 密钥通过环境变量注入：`FILESERVICE_APP_SECRET`（签名密钥，必改）、`FILESERVICE_ADMIN_USERNAME` / `FILESERVICE_ADMIN_PASSWORD`（后台登录）、`FILESERVICE_ADMIN_TOKEN`（管理接口 Token），云厂商密钥按 `QINIU_*` / `ALIYUN_*` / `TENCENT_*` 注入；
- 镜像内默认配置是 `configs/config.docker.yaml`（仅内存服务商，云厂商在后台添加），想用自己的 YAML 就挂载到 `/app/config.yaml`（只读即可），后台配置仍然优先；
- compose 里的默认密钥仅用于本地体验，生产必须通过 `.env` 覆盖。

### 单二进制

构建单二进制：

```bash
cd web && npm install && npm run build && cd ..
go build -o fs-gateway ./cmd/gateway
```

产物就一个二进制加一个 `config.yaml`（运行时再生成 `data/`）。macOS 用 launchd、Linux 用 systemd 常驻即可。公网部署建议前面加 Nginx / Caddy 反代并强制 HTTPS，因为管理后台和签名下载都是 HTTP。

如果网关和云主机在同一家云，把 provider 的 `internal: true` 打开（阿里走 `-internal` 端点、腾讯走 `tencentcos.cn` 内网域名），上传下载走内网更快还免流量费；七牛 SDK 本来就就近接入，不用配。

## 常见问题

**为什么下载不经过网关？**
网关只做鉴权和签名，302 跳转到云厂商的短时私有 URL，客户端直连 CDN，省带宽也省内存。

**文件一定私密吗？**
默认 `private: true` 全部私密；只有显式改成 `private: false` 的 bucket 才允许公开访问。

**后台配置存在哪？**
`data/config.json`，路径可以用 `server.config_store` 改。YAML 里的 `providers` / `buckets` 会被它覆盖。

**一个服务商多个 bucket、多个服务商同名 bucket？**
一个服务商可以有多个 bucket；系统内 Bucket 名必须全局唯一，标准 API 路径只用 Bucket 名。旧版 `服务商/bucket` 路径会按兼容规则解析，但新接入应使用 `/{bucket}/...`。

**能不能用 RPC 调用？**
目前是 REST JSON over HTTP，任何语言用标准 HTTP 客户端就能调（示例见 `examples/`）。网关层很薄，以后需要 gRPC 可以在 `internal/api` 旁边加一个 gRPC 服务，直接复用 `internal/provider` 和 `internal/upload`。

**下载 403 怎么办？**
① 直接把 `/api/v1/files/...` 当下载地址会因缺少 `exp` / `sig` 返回 403，应先 `GET /api/v1/url/...` 取签名链接；② 签名过期了，重新获取；③ 七牛私有桶没配下载域名；④ 网关时间不同步。若返回 `permission denied: key has no ... on <bucket>`，检查密钥是否授权了路径中的真实 Bucket。

**页面打不开 / ERR_CONNECTION_REFUSED？**
网关没起来。先 `curl http://127.0.0.1:8080/healthz`，再确认启动日志和 `auth.app_secret` 不是示例值。

## 如何扩展

**新增一个云厂商**：在 `internal/provider/<name>/` 实现 `Provider` 接口（`Name / Put / Open / Delete / Copy / Move / Stat / List / SignedDownloadURL / UploadToken`），在 `internal/app/app.go` 的 `buildProviders` 注册构造分支，在 `internal/config` 的 `ProviderConfig` 加字段并补校验，再在前端「服务商管理」页的表单里加上对应字段。

**新增一个 API**：在 `internal/api/api.go` 注册路由，在 `internal/api/handlers.go` 里实现 handler（复用 `writeJSON / writeError / decodeJSON / s.route` 这些辅助函数），前端在 `web/src/api/client.ts` 封装调用，再补测试。

写代码时注意：上传下载一律流式，别把大对象读进内存；错误用 `errors.Is` 匹配 `provider.ErrNotFound` 这类哨兵错误，让 `writeProviderError` 统一映射 HTTP 状态码；Provider 实例要并发安全；配置校验失败要整体拒绝，避免半生效；日志用 `log/slog`。
