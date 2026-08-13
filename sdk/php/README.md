# FileService PHP SDK

纯 PHP（curl）实现，无第三方依赖，PHP 7.4+。能力与 Python/Go SDK 对齐：直传、分片断点续传、签名下载、云厂商直传凭证、文件管理。

## 安装

```bash
# 本仓库内使用
composer install --working-dir=sdk/php
# 或发布到私有 packagist 后
composer require fileservice/sdk
```

## 用法

```php
<?php
require 'vendor/autoload.php';
use Fileservice\Client;

$c = new Client('http://127.0.0.1:8080', 'your-admin-token');

// 直传
$c->uploadDirect('qiniu', 'agent-resume', 'a/b.png', '/path/b.png');

// 分片上传 + 断点续传（传 $sessionId 续传）
$obj = $c->upload('qiniu', 'agent-resume', 'big/backup.zip', '/path/backup.zip');

// 签名下载链接（文件私密时有效）
$url = $c->mintUrl('qiniu', 'agent-resume', 'a/b.png', 3600, true)['url'];

// 文件管理
$items = $c->listFiles('qiniu', 'agent-resume', 'a/');
$c->createFolder('qiniu', 'agent-resume', 'a/newdir');
$c->copy('qiniu/agent-resume/a.txt', ['provider' => 'qiniu', 'bucket' => 'agent-resume', 'key' => 'b.txt']);
$c->delete('qiniu', 'agent-resume', 'a/old/');
```

## 方法一览

| 方法 | 说明 |
| --- | --- |
| `login($username, $password)` | 用户名密码登录 |
| `listBuckets()` / `listProviderBuckets($provider)` | bucket 列表 / 云厂商 bucket 发现 |
| `getConfig()` / `putConfig($providers, $buckets)` | 系统配置读取 / 写入 |
| `listFiles($p, $b, $prefix, $folder, $marker, $limit)` | 列目录（目录视图） |
| `stat($p, $b, $key)` | 对象元信息 |
| `delete($p, $b, $key)` | 删除（key 以 `/` 结尾递归删文件夹） |
| `createFolder($p, $b, $folder)` | 建空文件夹 |
| `copy($src, $dst)` / `move($src, $dst)` | 复制 / 移动（重命名） |
| `mintUrl($p, $b, $key, $expires, $download)` | 签名下载链接 |
| `download($p, $b, $key, $dest)` | 签名后下载到本地 |
| `uploadDirect($p, $b, $key, $file)` | 直传小文件 |
| `upload($p, $b, $key, $file, ...)` | 分片上传 + 断点续传 |
| `uploadToken($p, $b, $key, ...)` | 云厂商直传凭证 |

## 注意

- key 为 `provider/bucket/key` 三段，各段分别 URL 编码；中文/空格 key 无需自行编码。
- 上传凭证场景：`uploadToken()` 只签发凭证，客户端需自行把文件 PUT 到云厂商（见 docs/API.md §9）。
- 本目录在无 PHP 环境时无法自动验证，建议在装有 PHP 7.4+ / composer 的环境执行 `composer validate` 与 `php -l src/*.php`。
