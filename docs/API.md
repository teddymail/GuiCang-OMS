# GuiCang-OMS（归藏）HTTP API 文档

> 面向需要接入的其他系统（Python / Go / PHP / Java / Node.js 等）。所有接口均为 **REST JSON over HTTP**，
> 任何语言的 HTTP 客户端都可以直接调用，**不需要 gRPC/RPC 框架**。

- Base URL：`http://<gateway-host>:8080`
- 管理接口鉴权：请求头 `Authorization: Bearer <admin_token>`
- 机器可读规范：见同目录 [`openapi.yaml`](./openapi.yaml)（可导入 Apifox / Postman / 生成 SDK）

---

## 1. 接入总览

| 能力 | 接口 | 典型用途 |
| --- | --- | --- |
| 鉴权 | `POST /api/v1/admin/login` | 后台用户名密码换会话 Token |
| 接入密钥 | `GET/POST /api/v1/admin/keys*` | 为外部系统签发受控密钥（`sk_xxx`），按 bucket 授权 |
| 上传（直传） | `PUT/POST /api/v1/files/{bucket}/{key}` | 小文件、服务端中转 |
| 上传（分片续传） | `/api/v1/upload/sessions*` | 大文件、弱网、断点续传 |
| 上传（直传凭证） | `POST /api/v1/upload-tokens` | 公网客户端直传云厂商，不经网关 |
| 下载 | `GET /api/v1/url/...` → 签名链接 → 302 | 私密下载 / 预览 |
| 文件管理 | list / meta / delete / copy / move / folders | 目录浏览、管理 |
| 运行时配置 | `GET/PUT /api/v1/admin/config` | 服务商与 Bucket 管理 |

**推荐路径**：

- 内部服务（可信）→ 直传 `PUT` 或分片会话；
- 外部/公网客户端（不可信）→ `upload-tokens` 拿云厂商直传凭证，文件不经过网关；
- 下载 → 网关签发签名链接，302 直连 CDN。

---

## 2. 通用约定

### 2.1 标识规则

- **bucket 标识**：系统内**全局唯一**的名称（建议格式：`服务商-真实桶名`，如 `qiniu-agent-resume`、`demo`）。服务商在网关内部解析，上游调用时**只需要 bucket，不需要知道底层服务商**；配置里用 `remote_name` 记录云厂商真实桶名（留空则等于名称）。
- **API 路径**：标准路径只包含全局唯一 Bucket 名。旧版 `/{provider}/{bucket}/...` 路径仍兼容，但不建议新接入使用；任一时刻请以 `/api/v1/my/buckets` 返回的名称为准。
- **key（对象路径）**：支持任意层级，如 `dir/sub/file.png`。放在 URL 路径中的 key 段需要做 **一次** URL 编码
  （中文、空格等），网关侧会原样解码后再操作云厂商对象。
  - 例如 bucket=`qiniu-agent-resume`、key = `qiniu测试/111.png` → 路径写成 `/api/v1/files/qiniu-agent-resume/qiniu%E6%B5%8B%E8%AF%95/111.png`；
  - 不要在 key 中再编码 `%`（会导致二次编码，签名校验失败）。
- **文件夹**：key 以 `/` 结尾即视为目录（如 `docs/`）。

### 2.2 鉴权

| 场景 | 方式 |
| --- | --- |
| 管理接口 | 请求头 `Authorization: Bearer <admin_token>` |
| 后台登录 | `POST /api/v1/admin/login` 换会话 Token（`<exp>.<sig>`，有效期 `admin_session_ttl`） |
| 接入密钥（文件接口） | 请求头 `Authorization: Bearer <sk_xxx>`，权限 = 密钥绑定的 bucket × 权限点 |
| 私密下载 | 网关签名 URL 的 `exp` + `sig` 查询参数 |

> 未配置 `admin_password` 时，`admin_token` 同时作为登录密码。
>
> **文件接口只认接入密钥（`sk_xxx`）**：上传 / 下载 / 删除 / 列表等文件类接口传 admin_token 或登录会话 Token 一律返回 401。

### 2.3 请求/响应格式

- 请求、响应体均为 JSON（`Content-Type: application/json`），上传接口除外；
- 错误统一返回 `{"error": "<message>"}`，配合 HTTP 状态码（见 §9）；
- 时间字段：`last_modified` / `created_at` / `expires_at` 为 RFC3339 字符串。

---

## 3. 鉴权接口

### 3.1 后台登录

`POST /api/v1/admin/login`

请求：

```json
{ "username": "admin", "password": "admin123456" }
```

响应 `200`：

```json
{
  "token": "1786649036.<hex-sig>",
  "expires_at": "2026-08-15T03:00:00Z"
}
```

```bash
curl -X POST http://127.0.0.1:8080/api/v1/admin/login \
  -H 'Content-Type: application/json' \
  -d '{"username":"admin","password":"admin123456"}'
```

---

### 3.2 接入密钥（App Key）管理

后台签发的受控密钥，供外部系统调用文件接口。**外部系统不要拿 Admin Token 调文件接口**，
用密钥把权限收窄到指定全局唯一 Bucket 与操作。

权限点：

| 权限 | 允许的操作 |
| --- | --- |
| `read` | 文件列表、元数据、签名下载链接、网关中转下载 |
| `write` | 直传、建文件夹、直传凭证、分片上传会话 |
| `delete` | 删除文件 / 文件夹 |
| `manage` | 复制 / 移动，且隐含以上全部权限 |

#### 新建密钥

`POST /api/v1/admin/keys`

请求：

```json
{
  "name": "订单系统",
  "enabled": true,
  "buckets": [
    { "bucket": "qiniu-agent-resume", "perms": ["read", "write"] },
    { "bucket": "aliyun-ali-bucket", "perms": ["read"] }
  ],
  "expires_at": "2027-01-01T00:00:00Z"
}
```

响应 `201`。新密钥创建成功后立即生效，创建后的下一次文件请求就可以使用，无需等待或刷新：

```json
{
  "key": {
    "id": "ak_...",
    "name": "订单系统",
    "enabled": true,
    "secret_available": true,
    "buckets": [...]
  },
  "secret": "sk_...",
  "warning": "secret is available to authenticated administrators; store it securely"
}
```

#### 其他管理接口

| 方法 | 路径 | 说明 |
| --- | --- | --- |
| `GET` | `/api/v1/admin/keys` | 密钥列表（不含明文和哈希，`secret_available` 标识能否查看） |
| `GET` | `/api/v1/admin/keys/{id}/secret` | 由管理员查看已签发的新密钥明文 |
| `PUT` | `/api/v1/admin/keys/{id}` | 编辑：改名 / 启停 / 改授权 / 改过期时间 |
| `DELETE` | `/api/v1/admin/keys/{id}` | 删除（立即失效） |

新密钥同时保存明文与 SHA-256 哈希：鉴权通过哈希索引同步完成，明文仅供已登录管理员在后台查看。
`server.keys_store`（默认 `data/appkeys.json`）因此包含可直接使用的 Bearer 凭证，服务会将其权限限制为 `0600`。
升级前创建的旧密钥只有不可逆哈希，仍可鉴权但不能查看明文；查看接口会返回 `409`，请新建密钥替换。

#### 外部系统使用示例

```bash
# 列表（需要 read）
curl -H "Authorization: Bearer sk_xxxx" \
  "http://127.0.0.1:8080/api/v1/buckets/qiniu-agent-resume/files?prefix=docs/"

# 直传（需要 write）
curl -X PUT -H "Authorization: Bearer sk_xxxx" \
  -H 'Content-Type: image/jpeg' --data-binary @photo.jpg \
  "http://127.0.0.1:8080/api/v1/files/qiniu-agent-resume/photo.jpg"

# 直传凭证（需要 write）：拿云厂商上传令牌给公网客户端
curl -X POST -H "Authorization: Bearer sk_xxxx" \
  -H 'Content-Type: application/json' \
  -d '{"bucket":"qiniu-agent-resume","key":"uploads/photo.jpg","expires_seconds":3600}' \
  "http://127.0.0.1:8080/api/v1/upload-tokens"
```

权限不足时返回 `403 {"error": "permission denied: key has no <perm> on <bucket>"}`；
密钥被停用 / 过期 / 删除后返回 `401`。

> 如果错误里出现 `key has no write on qiniu`，说明请求被旧版路由误把服务商名当成了 Bucket。
> 当前版本会把旧路径 `qiniu/<bucket>/...` 规范化为真实 Bucket；标准请求仍应写成 `/<bucket>/...`。

---

## 4. 上传

### 4.1 直传（原始字节流，推荐服务端使用）

`PUT /api/v1/files/{bucket}/{key}`

> 文件接口鉴权用接入密钥：`TOKEN=sk_xxx`（后台「接入密钥」页签发），登录 Token 不适用。

- 请求体：文件原始字节（`--data-binary @file`）
- 请求头：
  - `Content-Type`：文件 MIME（可选）
  - `x-fs-meta-*`：自定义元数据（可选，如 `x-fs-meta-author: alice`）
- 单请求体积上限：`server.max_body_bytes`（默认 1 GiB）

响应 `200`：

```json
{
  "object": {
    "key": "photo.jpg",
    "size": 145119,
    "etag": "FojAR4wNR8PM2bF2tTsl-g6Hiu9G",
    "mime_type": "image/jpeg",
    "last_modified": "2026-08-14T02:56:00Z",
    "storage_class": "standard",
    "region": "z1"
  }
}
```

```bash
curl -X PUT 'http://127.0.0.1:8080/api/v1/files/qiniu-agent-resume/photo.jpg' \
  -H "Authorization: Bearer $TOKEN" \
  -H 'Content-Type: image/jpeg' \
  --data-binary @photo.jpg
```

### 4.2 直传（multipart 表单）

`POST /api/v1/files/{bucket}/{key}`

- 表单字段：`file`（文件）、`mime_type`（可选覆盖类型）
- 响应同上 `{"object": {...}}`

### 4.3 分片上传 + 断点续传（大文件，见 §7 协议）

1. `POST /api/v1/upload/sessions` 创建会话
2. `PUT /api/v1/upload/sessions/{id}/chunks/{index}` 逐片上传
3. `POST /api/v1/upload/sessions/{id}/complete` 合并写入云端

### 4.4 直传凭证（公网客户端直传云厂商）

`POST /api/v1/upload-tokens`

请求：

```json
{
  "bucket": "qiniu-agent-resume",
  "key": "upload/photo.png",
  "expires_seconds": 3600,
  "storage_type": "standard"
}
```

响应 `200`：

```json
{
  "provider": "qiniu",
  "token": "<七牛上传令牌 / OSS预签名PUT URL / COS预签名URL>",
  "expires_at": "2026-08-14T03:36:00Z"
}
```

> 拿到 token 后，客户端绕过网关直接把文件发给云厂商：七牛用上传令牌（FormUploader / 表单直传），
> 阿里/腾讯用返回的预签名 URL 直接 `PUT`。网关不接触文件内容。

---

## 5. 下载

### 5.1 生成签名链接（管理端）

`GET /api/v1/url/{bucket}/{key}`

查询参数：

| 参数 | 说明 |
| --- | --- |
| `expires` | 链接有效期（秒），默认 `auth.default_ttl`（15m），上限不超过默认值 |
| `download` | `1` 时强制附件下载（文件名由云端返回） |

响应 `200`：

```json
{
  "url": "http://127.0.0.1:8080/api/v1/files/qiniu-agent-resume/photo.jpg?download=1&exp=1786649600&sig=<hex>",
  "resource": "/api/v1/files/qiniu-agent-resume/photo.jpg",
  "expires_at": "2026-08-14T03:33:20Z"
}
```

### 5.2 使用签名链接下载

`GET /api/v1/files/{bucket}/{key}?exp=...&sig=...`

- 网关校验签名（过期 / 篡改 / `bind_ip` 开启时 IP 不匹配 → 403）；
- 通过后 **302 重定向**到云厂商**短时**私有 URL（有效期 `auth.upstream_ttl`），客户端直连 CDN 下载；
- 浏览器/HTTP 客户端默认自动跟随 302。

> `/api/v1/files/...` 不能跳过签名直接当公开下载地址；未携带 `exp` / `sig` 时返回
> `403 {"error":"missing or invalid exp"}` 是预期行为。请先调用 `GET /api/v1/url/...`。

```bash
# 浏览器直接打开 minted url 即可；命令行：
curl -L -o photo.jpg "http://127.0.0.1:8080/api/v1/files/...?exp=...&sig=..."
```

### 5.3 网关中转下载（可选）

`GET /api/v1/relay/{bucket}/{key}`（需 admin Token）

- 文件经网关流式转发（不缓冲内存），支持 HTTP `Range`（视频拖动/断点下载）；
- 适合网关与云厂商同内网、客户端无法直连 CDN 的场景。

---

## 6. 文件管理

### 6.1 列表

`GET /api/v1/buckets/{bucket}/files`

查询参数：

| 参数 | 说明 |
| --- | --- |
| `prefix` | 只列该前缀下的对象（目录定位） |
| `folder` | `1` 时目录视图：只返回该层文件 + 文件夹（推荐） |
| `marker` | 分页游标（响应中返回，下一页带上） |
| `limit` | 每页数量，默认 100，上限 1000 |

响应 `200`：

```json
{
  "items": [
    {
      "key": "docs/",
      "size": 0,
      "mime_type": "application/x-directory"
    },
    {
      "key": "docs/report.pdf",
      "size": 245760,
      "etag": "FojAR4wNR8PM2bF2tTsl-g6Hiu9G",
      "mime_type": "application/pdf",
      "last_modified": "2026-08-13T10:00:00Z",
      "storage_class": "standard",
      "region": "z1"
    }
  ],
  "marker": ""
}
```

### 6.2 元数据

`GET /api/v1/meta/{bucket}/{key}` → `{"object": {...}}`

对象字段见 §10 数据模型。

### 6.3 删除

- 文件：`DELETE /api/v1/files/{bucket}/{key}` → `{"deleted": "photo.jpg"}`
- 文件夹（递归）：key 以 `/` 结尾 → `{"deleted_folder": "docs/", "objects": 12}`

### 6.4 复制 / 移动

`POST /api/v1/ops/copy` 或 `POST /api/v1/ops/move`

请求：

```json
{
  "src": { "bucket": "qiniu-agent-resume", "key": "a.txt" },
  "dst": { "bucket": "qiniu-agent-resume", "key": "docs/b.txt" }
}
```

响应 `200`：

```json
{ "moved": 1, "src": "a.txt", "dst": "docs/b.txt" }
```

- key 以 `/` 结尾时递归复制/移动整个文件夹；
- 支持跨 bucket（同服务商）复制/移动；禁止把文件夹移动进自身子目录。

### 6.5 创建文件夹

`PUT /api/v1/folders/{bucket}/{key}`（key 必须以 `/` 结尾）

响应 `200`：`{"object": {...}}`

### 6.6 服务商与 Bucket 配置

- 列表（管理）：`GET /api/v1/buckets` → `{"buckets": [{"name","provider","domain","private"}]}`
- **接入密钥视角**：`GET /api/v1/my/buckets` → 只返回该密钥被授权的 bucket 及权限：
  `{"buckets": [{"name","provider","domain","private","perms":["read","write"]}]}`。接入系统用 `sk_xxx` 即可发现可用 bucket，无需管理权限。
- 自动发现：`GET /api/v1/providers/{provider}/buckets` → `{"buckets": [{"name","region","domain"}]}`（七牛/阿里/腾讯）
- 运行时配置：
  - `GET /api/v1/admin/config` → 当前 `{"providers": {...}, "buckets": [...]}`
  - `PUT /api/v1/admin/config` → 原子替换（校验失败整体拒绝、原配置不变），成功返回最新配置

---

## 7. 分片上传 / 断点续传协议

### 7.1 创建会话

`POST /api/v1/upload/sessions`

请求：

```json
{
  "bucket": "qiniu-agent-resume",
  "key": "video/big.mp4",
  "total_size": 10737418240,
  "chunk_size": 8388608,
  "mime_type": "video/mp4",
  "storage_type": "standard",
  "session_id": "上次的session_id（可选，续传时传）"
}
```

- `chunk_size`：默认 8 MiB，合法范围 1 MiB ~ 512 MiB；
- 传 `session_id` 且 bucket/key/大小一致时，直接返回原会话（续传）。

响应 `201`：

```json
{
  "id": "8025ef2b...",
  "bucket": "qiniu-agent-resume",
  "key": "video/big.mp4",
  "total_size": 10737418240,
  "chunk_size": 8388608,
  "total_chunks": 1280,
  "mime_type": "video/mp4",
  "storage_type": "standard",
  "created_at": "2026-08-14T03:00:00Z",
  "updated_at": "2026-08-14T03:00:00Z",
  "uploaded": [],
  "missing": [0, 1, 2, 3]
}
```

### 7.2 上传分片

`PUT /api/v1/upload/sessions/{id}/chunks/{index}`（`index` 从 0 开始）

- 请求体：该分片的原始字节，长度 ≤ `chunk_size`；
- 响应 `200`：

```json
{
  "index": 3,
  "size": 8388608,
  "sha256": "<hex>",
  "uploaded": [{"index": 0, "size": 8388608, "sha256": "..."}],
  "missing": [4, 5, 6]
}
```

### 7.3 查询进度（断点续传）

`GET /api/v1/upload/sessions/{id}` → 会话详情（`uploaded` / `missing`），网关重启后依然可用。

### 7.4 合并完成

`POST /api/v1/upload/sessions/{id}/complete`

- 所有分片齐全后调用；网关流式合并后写入云端；
- 成功 → `{"object": {...}}`，会话删除；
- 失败 → 会话保留，可重试 `complete`。

### 7.5 中止

`DELETE /api/v1/upload/sessions/{id}` → `204 No Content`

### 7.6 续传要点（给接入方）

1. 客户端把 `session_id` 持久化（数据库 / localStorage）；
2. 重新上传同一文件时带 `session_id` → 服务端返回已传分片；
3. 只传 `missing` 列表里的分片；每传 N 片可 `GET` 一次刷新进度；
4. 全部传完后 `complete`。

---

## 8. 存储类型

| 网关标识 | 含义 | 七牛 fileType | 阿里 OSS | 腾讯 COS |
| --- | --- | --- | --- | --- |
| `standard` | 标准存储 | 0 | Standard | STANDARD |
| `infrequent` | 低频存储 | 1 | IA | STANDARD_IA |
| `archive` | 归档存储 | 2 / 4（归档直读） | Archive | ARCHIVE |
| `deep_archive` | 深度归档 | 3 | ColdArchive | DEEP_ARCHIVE |

在分片会话创建或 `upload-tokens` 时通过 `storage_type` 指定。

---

## 9. 错误码

| HTTP | 含义 |
| --- | --- |
| `400` | 参数 / JSON 校验失败 |
| `401` | 缺少或无效 admin Token |
| `403` | 签名过期 / 不匹配 / IP 不匹配（bind_ip），或云厂商拒绝 |
| `404` | 对象不存在 / bucket 未配置 |
| `409` | 目标已存在 / 会话未完成 |
| `501` | 供应商不支持该操作 |
| `503` | 功能未启用（如分片 store 未配置） |

响应体统一 `{"error": "..."}`。

---

## 10. 数据模型

### ObjectInfo（对象 / 文件）

```json
{
  "key": "docs/report.pdf",
  "size": 245760,
  "etag": "FojAR4wNR8PM2bF2tTsl-g6Hiu9G",
  "mime_type": "application/pdf",
  "last_modified": "2026-08-13T10:00:00Z",
  "storage_class": "standard",
  "md5": "...",
  "region": "z1",
  "status": 0,
  "restore_status": 0,
  "end_user": "...",
  "expiration": 0,
  "metadata": { "author": "alice" }
}
```

> 七牛特有字段（md5 / restore_status / end_user / expiration / metadata）仅七牛 Stat 返回；
> 目录对象（key 以 `/` 结尾）的 `mime_type` 为 `application/x-directory`。

### Bucket

```json
{ "name": "agent-resume", "provider": "qiniu", "domain": "https://cdn.example.com", "private": true }
```

---

## 11. 接入示例

### Python（标准库）

```python
import json, urllib.request

BASE = "http://127.0.0.1:8080"
# 文件接口建议用后台签发的接入密钥（sk_xxx）代替 Admin Token，
# 权限被限制在密钥绑定的 bucket 与操作内。
TOKEN = "sk_your-app-key"

def api(method, path, data=None, headers=None):
    req = urllib.request.Request(BASE + path, method=method,
                                 data=data, headers=headers or {})
    req.add_header("Authorization", "Bearer " + TOKEN)
    if data is not None:
        req.add_header("Content-Type", "application/json")
    with urllib.request.urlopen(req) as r:
        return json.loads(r.read())

# 列表
items = api("GET", "/api/v1/buckets/qiniu-agent-resume/files?folder=1")["items"]

# 直传
with open("photo.jpg", "rb") as f:
    req = urllib.request.Request(BASE + "/api/v1/files/qiniu-agent-resume/photo.jpg",
                                 data=f.read(), method="PUT")
    req.add_header("Authorization", "Bearer " + TOKEN)
    req.add_header("Content-Type", "image/jpeg")
    with urllib.request.urlopen(req) as r:
        print(json.loads(r.read()))

# 签名下载链接
url = api("GET", "/api/v1/url/qiniu-agent-resume/photo.jpg")["url"]
urllib.request.urlretrieve(url, "downloaded.jpg")
```

完整示例见 `examples/python/upload.py`、`examples/go/upload/main.go`、`examples/php/upload.php`。

### 官方 SDK（推荐）

无需手写 HTTP 调用，三语 SDK 已封装全部接口（含分片断点续传、签名下载、中文 key 编码），
安装与用法见 [`sdk/README.md`](../sdk/README.md)：

- Python：`pip install -e ./sdk/python`，`from fileservice import Client`
- Go：`require fileservice/sdk` + `replace fileservice/sdk => ../../sdk/go`，`import "fileservice/sdk"`
- PHP：`composer require fileservice/sdk`，`use Fileservice\Client;`

---

## 12. 为什么用 HTTP 而不是 RPC

- 文件传输本质是**字节流 + 重定向 + Range**，HTTP 天然支持（分片、Range、CDN 302、预签名 URL）；gRPC 流式反而绕不开这些，收益有限；
- 所有语言都有成熟的 HTTP 客户端，接入零依赖（示例仅用标准库）；
- 网关层很薄，若未来确实需要 gRPC，可在 `internal/api` 旁新增 gRPC 服务复用 `internal/provider` 与 `internal/upload`，不影响现有 REST 接口。
