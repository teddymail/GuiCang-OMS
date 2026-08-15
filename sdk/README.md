# 多语言 SDK

GuiCang-OMS（归藏）网关为三种语言提供官方 SDK，能力完全对齐：直传、分片断点续传、签名下载、云厂商直传凭证、文件管理（列目录 / 统计 / 删除 / 复制 / 移动 / 建文件夹）。

> bucket 参数是系统内**全局唯一**的名称（建议格式：`服务商-真实桶名`，如 `qiniu-agent-resume`），
> 服务商在网关内部解析，上游不需要知道底层是七牛 / 阿里 / 腾讯。

| 语言 | 目录 | 安装方式 | 依赖 |
| --- | --- | --- | --- |
| Python | `sdk/python/` | `pip install -e ./sdk/python` | 仅标准库（urllib），Python 3.7+ |
| Go | `sdk/go/` | `go get` / `replace` 本地引用 | 仅标准库（net/http），Go 1.22+ |
| PHP | `sdk/php/` | `composer require fileservice/sdk` | curl + json 扩展，PHP 7.4+ |

> 鉴权分两套（见 README「鉴权与安全」）：**文件接口**（上传 / 下载 / 管理）只认后台「接入密钥」页签发的
> `sk_xxx` 密钥（绑定 bucket + 读 / 写 / 删 / 管理权限）；**管理接口**（配置 / 接入密钥管理）用登录会话
> 或 admin_token。SDK 的 `token` 参数对应接入密钥，管理接口另有 `admin_token` 参数（可省略）；调用
> `login()` 后两个凭证会自动写入。SDK 内部自动处理 key 的分段 URL 编码（中文 / 空格 key 无需自行转义）。

## 快速示例

```python
# pip install -e ./sdk/python
from fileservice import Client
c = Client("http://127.0.0.1:8080", token="sk_your-app-key")
c.upload("qiniu-agent-resume", "a/b.png", "/path/b.png")
url = c.mint_url("qiniu-agent-resume", "a/b.png", download=True)["url"]
```

```go
// 本地引用：go.mod 里加
//   require fileservice/sdk v0.0.0
//   replace fileservice/sdk => ../../sdk/go
import "fileservice/sdk"

c := fileservice.New("http://127.0.0.1:8080")
c.SetToken("sk_your-app-key")
obj, err := c.Upload(ctx, "qiniu-agent-resume", "a/b.png", "/path/b.png", fileservice.ChunkedUploadOptions{})
u, _ := c.MintURL(ctx, "qiniu-agent-resume", "a/b.png", fileservice.MintURLOptions{Download: true})
```

```php
// composer require fileservice/sdk
use Fileservice\Client;
$c = new Client('http://127.0.0.1:8080', 'sk_your-app-key');
$c->upload('qiniu-agent-resume', 'a/b.png', '/path/b.png');
$url = $c->mintUrl('qiniu-agent-resume', 'a/b.png', 3600, true)['url'];
```

## 分片断点续传

三个 SDK 的上传方法都支持续传：创建会话时传入上次的 `session_id`，网关返回已传分片列表，SDK 自动跳过已传分片。

```python
obj = c.upload("qiniu-agent-resume", "big.zip", "/path/big.zip", session_id="上次的 session id")
```

```go
obj, err := c.Upload(ctx, "qiniu-agent-resume", "big.zip", "/path/big.zip",
    fileservice.ChunkedUploadOptions{SessionID: "上次的 session id"})
```

```php
$obj = $c->upload('qiniu-agent-resume', 'big.zip', '/path/big.zip', 'standard', Client::DEFAULT_CHUNK_SIZE, '上次的 session id');
```

## 方法对照

| 能力 | Python | Go | PHP |
| --- | --- | --- | --- |
| 登录 | `login(u, p)` | `Login(ctx, u, p)` | `login($u, $p)` |
| bucket 列表（管理） | `list_buckets()` | `ListBuckets(ctx)` | `listBuckets()` |
| 我的 bucket（接入密钥视角） | `list_my_buckets()` | `ListMyBuckets(ctx)` | `listMyBuckets()` |
| 云厂商 bucket 发现 | `list_provider_buckets(p)` | `ListProviderBuckets(ctx, p)` | `listProviderBuckets($p)` |
| 系统配置读写 | `get_config()` / `put_config(p, b)` | `GetConfig(ctx)` / `PutConfig(ctx, p, b)` | `getConfig()` / `putConfig($p, $b)` |
| 列目录 | `list_files(p, b, prefix, folder, ...)` | `ListFiles(ctx, p, b, opts)` | `listFiles($p, $b, $prefix, $folder, ...)` |
| 元信息 | `stat(p, b, key)` | `Stat(ctx, p, b, key)` | `stat($p, $b, $key)` |
| 删除（支持文件夹递归） | `delete(p, b, key)` | `Delete(ctx, p, b, key)` | `delete($p, $b, $key)` |
| 建文件夹 | `create_folder(p, b, folder)` | `CreateFolder(ctx, p, b, folder)` | `createFolder($p, $b, $folder)` |
| 复制 / 移动 | `copy(src, dst)` / `move(src, dst)` | `Copy(ctx, src, dst)` / `Move(ctx, src, dst)` | `copy($src, $dst)` / `move($src, $dst)` |
| 签名下载链接 | `mint_url(p, b, key, ...)` | `MintURL(ctx, p, b, key, opts)` | `mintUrl($p, $b, $key, ...)` |
| 下载到本地 | `download(p, b, key, dest)` | `Download(ctx, p, b, key, dest)` | `download($p, $b, $key, $dest)` |
| 直传（小文件） | `upload_direct(p, b, key, path)` | `UploadDirect(ctx, p, b, key, path, opts)` | `uploadDirect($p, $b, $key, $path)` |
| 分片上传 + 续传 | `upload(p, b, key, path, session_id=...)` | `Upload(ctx, p, b, key, path, opts)` | `upload($p, $b, $key, $path, ..., $sessionId)` |
| 云厂商直传凭证 | `upload_token(p, b, key, ...)` | `UploadToken(ctx, p, b, key, opts)` | `uploadToken($p, $b, $key, ...)` |

## 验证状态

- Python SDK：`sdk/python/fileservice/` 纯标准库实现，离线测试 10 项全部通过（含中文 key 编码、分片续传、错误处理），运行 `python3 sdk/python/tests/test_client.py`。
- Go SDK：`sdk/go/` 纯标准库实现，`go test ./...` 离线用例全部通过；`examples/go/upload` 独立 module 可编译。
- PHP SDK：`sdk/php/` 已在无 PHP 环境完成静态核对；建议在装有 PHP 7.4+ / composer 的环境执行 `composer validate` 和 `php -l src/*.php` 后联调。

## 接入完整示例

`examples/` 下每个语言的示例都已改为直接导入 SDK 包，运行方式见各文件头部注释：

- `examples/python/upload.py`
- `examples/go/upload/main.go`
- `examples/php/upload.php`
