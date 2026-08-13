<?php
/**
 * 使用 fileservice PHP SDK 的完整示例（直接 use 包）。
 *
 * 安装（任选其一）：
 *   composer install --working-dir=sdk/php          # 本仓库内
 *   composer require fileservice/sdk                # 发布到 packagist 后
 *
 * 用法：
 *   FS_BASE_URL=http://127.0.0.1:8080 FS_ADMIN_TOKEN=xxx FS_BUCKET=demo/demo \
 *       php examples/php/upload.php ./some-file.bin
 */

// 优先走 composer 自动加载；未安装 composer 时退化为手动加载 SDK 源码
$autoload = __DIR__ . '/../../sdk/php/vendor/autoload.php';
if (is_file($autoload)) {
    require $autoload;
} else {
    require __DIR__ . '/../../sdk/php/src/ApiException.php';
    require __DIR__ . '/../../sdk/php/src/Client.php';
}

use Fileservice\Client;

$base    = getenv('FS_BASE_URL') ?: 'http://127.0.0.1:8080';
$token   = getenv('FS_ADMIN_TOKEN') ?: 'change-me-admin-token';
$bucket  = getenv('FS_BUCKET') ?: 'demo/demo'; // 格式：provider/bucket
$file    = $argv[1] ?? '';
if ($file === '' || !is_file($file)) {
    fwrite(STDERR, "usage: php upload.php <file>\n");
    exit(2);
}

$parts = explode('/', $bucket, 2);
if (count($parts) !== 2) {
    fwrite(STDERR, "FS_BUCKET must be 'provider/bucket'\n");
    exit(2);
}
[$provider, $bucketName] = $parts;
$key = basename($file);

$c = new Client($base, $token);

// 分片上传 + 断点续传（传 $sessionId 可续传上次会话）
$obj = $c->upload($provider, $bucketName, $key, $file, 'standard', Client::DEFAULT_CHUNK_SIZE, null,
    static function (int $done, int $total): void {
        echo "progress: $done/$total\n";
    });
echo 'uploaded: ' . $obj['key'] . ' (' . $obj['size'] . " bytes)\n";

// 签名下载链接（bucket 为私有时必须走签名，链接带有效期）
$url = $c->mintUrl($provider, $bucketName, $key, 3600, true)['url'];
echo "signed url: $url\n";
