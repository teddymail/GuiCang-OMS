<?php

declare(strict_types=1);

namespace Fileservice;

/**
 * FileService 网关 PHP SDK（curl 实现，无第三方依赖）。
 *
 * 能力与 Python/Go SDK 对齐：直传、分片断点续传、签名下载、
 * 云厂商直传凭证、文件管理（列目录/统计/删除/复制/移动/建文件夹）。
 *
 * 用法：
 *   $c = new \Fileservice\Client('http://127.0.0.1:8080', 'sk_your-app-key'); // 接入密钥，文件接口唯一鉴权方式
 *   $c->upload('qiniu-agent-resume', 'a/b.png', '/path/b.png');
 *   $url = $c->mintUrl('qiniu-agent-resume', 'a/b.png')['url'];
 *
 * 管理接口（配置/接入密钥管理）用第二个参数传登录会话或 admin_token，
 * 或调用 login() 后自动写入；登录会话 Token 不能用于文件接口。
 */
class Client
{
    private string $baseUrl;
    private ?string $token;       // 接入密钥 sk_xxx，文件接口使用
    private ?string $adminToken;  // 登录会话 / admin_token，仅管理接口使用
    private float $timeout;

    /** 默认分片大小：8 MiB，与网关默认一致（允许 1 MiB ~ 512 MiB）。 */
    public const DEFAULT_CHUNK_SIZE = 8 * 1024 * 1024;

    public function __construct(string $baseUrl, ?string $token = null, ?string $adminToken = null, float $timeout = 60.0)
    {
        $this->baseUrl = rtrim($baseUrl, '/');
        $this->token = $token;
        $this->adminToken = $adminToken;
        $this->timeout = $timeout;
    }

    /** 设置接入密钥（sk_xxx），文件接口（上传/下载/管理）使用。 */
    public function setToken(string $token): void
    {
        $this->token = $token;
    }

    /** 设置管理接口令牌（登录会话 Token 或 admin_token）。 */
    public function setAdminToken(string $token): void
    {
        $this->adminToken = $token;
    }

    // ---------- 底层请求 ----------

    /**
     * 发送请求并解析 JSON 响应。
     *
     * @param mixed $body   数组时自动 JSON 编码；字符串时按原始字节发送
     * @return mixed 解析后的响应（数组/字符串/null）
     */
    /** 管理接口判断：/api/v1/buckets（列表）是管理接口，
     *  但 /api/v1/buckets/{bucket}/files 是文件接口，只认接入密钥。 */
    private static function isAdminPath(string $path): bool
    {
        return strpos($path, '/api/v1/admin/') === 0
            || strpos($path, '/api/v1/providers/') === 0
            || $path === '/api/v1/buckets';
    }

    private function request(string $method, string $path, $body = null, string $contentType = ''): mixed
    {
        $url = $this->baseUrl . $path;
        $headers = [];
        $cred = $this->token;
        if (self::isAdminPath($path) && $this->adminToken !== null && $this->adminToken !== '') {
            $cred = $this->adminToken;
        }
        if ($cred !== null && $cred !== '') {
            $headers[] = 'Authorization: Bearer ' . $cred;
        }
        $payload = $body;
        if (is_array($body)) {
            $payload = json_encode($body, JSON_UNESCAPED_UNICODE | JSON_UNESCAPED_SLASHES);
            $headers[] = 'Content-Type: application/json';
        } elseif ($contentType !== '') {
            $headers[] = 'Content-Type: ' . $contentType;
        }

        $ch = curl_init($url);
        curl_setopt_array($ch, [
            CURLOPT_CUSTOMREQUEST => $method,
            CURLOPT_RETURNTRANSFER => true,
            CURLOPT_TIMEOUT => (int) $this->timeout,
            CURLOPT_CONNECTTIMEOUT => 10,
            CURLOPT_HTTPHEADER => $headers,
            CURLOPT_FOLLOWLOCATION => false,
        ]);
        if ($payload !== null && $payload !== '') {
            curl_setopt($ch, CURLOPT_POSTFIELDS, $payload);
        }
        if ($method === 'HEAD' || $method === 'GET') {
            curl_setopt($ch, CURLOPT_HTTPGET, true);
        }
        $raw = curl_exec($ch);
        $status = (int) curl_getinfo($ch, CURLINFO_HTTP_CODE);
        $err = curl_error($ch);
        curl_close($ch);
        if ($err !== '') {
            throw new ApiException(0, 'curl error: ' . $err);
        }
        if ($status < 200 || $status >= 300) {
            $msg = '';
            $decoded = json_decode((string) $raw, true);
            if (is_array($decoded) && isset($decoded['error'])) {
                $msg = (string) $decoded['error'];
            }
            throw new ApiException($status, $msg !== '' ? $msg : "HTTP $status");
        }
        if ($raw === '' || $raw === null) {
            return null;
        }
        $decoded = json_decode((string) $raw, true);
        return $decoded !== null ? $decoded : $raw;
    }

    /**
     * 把 bucket/key 的每一段分别 rawurlencode 后拼接。
     * key 按 "/" 分段，保留目录层级（整体编码会把 "/" 变成 %2F，破坏网关路由）。
     * bucket 是系统内全局唯一的名称，服务商在网关内部解析。
     */
    private static function escapePath(string ...$segments): string
    {
        $out = [];
        foreach ($segments as $seg) {
            foreach (explode('/', $seg) as $part) {
                $out[] = rawurlencode($part);
            }
        }
        return implode('/', $out);
    }

    private static function objectPath(string $bucket, string $key): string
    {
        return '/api/v1/files/' . self::escapePath($bucket, $key);
    }

    // ---------- 鉴权与配置 ----------

    /** 用户名密码登录。登录返回两个凭证并分别写入：
     *  token = app_key（文件接口），adminToken = 会话 Token（管理接口）。 */
    public function login(string $username, string $password): array
    {
        $res = $this->request('POST', '/api/v1/admin/login', [
            'username' => $username,
            'password' => $password,
        ]);
        if (is_array($res)) {
            $this->token = $res['app_key'] ?? $this->token;
            $this->adminToken = $res['token'] ?? $this->adminToken;
        }
        return is_array($res) ? $res : [];
    }

    /** 已配置的 bucket 列表（管理接口，需 adminToken）。 */
    public function listBuckets(): array
    {
        $res = $this->request('GET', '/api/v1/buckets');
        return is_array($res) && isset($res['buckets']) ? $res['buckets'] : [];
    }

    /** 当前接入密钥（sk_xxx）可访问的 bucket 列表及权限。
     *  返回 [{name, provider, domain, private, perms}]，只含被授权的 bucket。 */
    public function listMyBuckets(): array
    {
        $res = $this->request('GET', '/api/v1/my/buckets');
        return is_array($res) && isset($res['buckets']) ? $res['buckets'] : [];
    }

    /** 拉取云厂商账户下可发现的 bucket 列表。 */
    public function listProviderBuckets(string $provider): array
    {
        $res = $this->request('GET', '/api/v1/providers/' . rawurlencode($provider) . '/buckets');
        return is_array($res) && isset($res['buckets']) ? $res['buckets'] : [];
    }

    /** 读取系统配置。 */
    public function getConfig(): array
    {
        $res = $this->request('GET', '/api/v1/admin/config');
        return is_array($res) ? $res : [];
    }

    /** 写入系统配置（providers 与 buckets 结构见 docs/API.md）。 */
    public function putConfig(array $providers, array $buckets): array
    {
        $res = $this->request('PUT', '/api/v1/admin/config', [
            'providers' => $providers,
            'buckets' => $buckets,
        ]);
        return is_array($res) ? $res : [];
    }

    // ---------- 文件管理 ----------

    /**
     * 列目录。$folder=true 时为目录视图（该层文件 + 文件夹）。
     *
     * @return array{items: array, marker: string}
     */
    public function listFiles(string $bucket, string $prefix = '', bool $folder = true, string $marker = '', int $limit = 100): array
    {
        $q = http_build_query([
            'prefix' => $prefix,
            'folder' => $folder ? '1' : '0',
            'limit' => $limit,
            'marker' => $marker,
        ]);
        $res = $this->request('GET', "/api/v1/buckets/" . self::escapePath($bucket) . "/files?$q");
        return is_array($res) ? $res : ['items' => [], 'marker' => ''];
    }

    /** 查询对象元信息。 */
    public function stat(string $bucket, string $key): array
    {
        $res = $this->request('GET', '/api/v1/meta/' . self::escapePath($bucket, $key));
        return is_array($res) && isset($res['object']) ? $res['object'] : [];
    }

    /** 删除对象；key 以 "/" 结尾时递归删除文件夹。 */
    public function delete(string $bucket, string $key): void
    {
        $this->request('DELETE', self::objectPath($bucket, $key));
    }

    /** 创建空文件夹（自动补 "/"）。 */
    public function createFolder(string $bucket, string $folder): array
    {
        if (substr($folder, -1) !== '/') {
            $folder .= '/';
        }
        $res = $this->request('PUT', '/api/v1/folders/' . self::escapePath($bucket, $folder));
        return is_array($res) && isset($res['object']) ? $res['object'] : [];
    }

    /**
     * 复制/移动对象。$src/$dst 支持数组 ['bucket','key'] 或 "bucket/key" 字符串。
     */
    public function copy($src, $dst): void
    {
        $this->request('POST', '/api/v1/ops/copy', ['src' => self::ref($src), 'dst' => self::ref($dst)]);
    }

    public function move($src, $dst): void
    {
        $this->request('POST', '/api/v1/ops/move', ['src' => self::ref($src), 'dst' => self::ref($dst)]);
    }

    // ---------- 下载 ----------

    /**
     * 生成网关签名下载链接。
     *
     * @return array{url: string, resource: string, expires_at: string}
     */
    public function mintUrl(string $bucket, string $key, ?int $expires = null, bool $download = false): array
    {
        $q = [];
        if ($expires !== null && $expires > 0) {
            $q['expires'] = (string) $expires;
        }
        if ($download) {
            $q['download'] = '1';
        }
        $qs = $q !== [] ? '?' . http_build_query($q) : '';
        $res = $this->request('GET', '/api/v1/url/' . self::escapePath($bucket, $key) . $qs);
        return is_array($res) ? $res : [];
    }

    /** 生成签名链接并下载到本地文件，返回写入的字节数。 */
    public function download(string $bucket, string $key, string $dest, ?int $expires = null): int
    {
        $url = $this->mintUrl($bucket, $key, $expires)['url'] ?? '';
        if ($url === '') {
            throw new ApiException(0, 'mint url failed');
        }
        $ch = curl_init($url);
        $fp = fopen($dest, 'wb');
        if ($fp === false) {
            throw new ApiException(0, "cannot open $dest for writing");
        }
        curl_setopt_array($ch, [
            CURLOPT_RETURNTRANSFER => true,
            CURLOPT_TIMEOUT => (int) $this->timeout,
            CURLOPT_CONNECTTIMEOUT => 10,
            CURLOPT_FOLLOWLOCATION => true, // 网关会 302 到云厂商 CDN
            CURLOPT_FILE => $fp,
        ]);
        curl_exec($ch);
        $status = (int) curl_getinfo($ch, CURLINFO_HTTP_CODE);
        $err = curl_error($ch);
        curl_close($ch);
        fclose($fp);
        if ($status < 200 || $status >= 300 || $err !== '') {
            @unlink($dest);
            throw new ApiException($status, $err !== '' ? "curl error: $err" : "download failed: HTTP $status");
        }
        return (int) filesize($dest);
    }

    // ---------- 上传 ----------

    /**
     * 直传（PUT 原始字节流），适合小文件。大文件请用 upload() 分片。
     *
     * @return array 对象信息
     */
    public function uploadDirect(string $bucket, string $key, string $filePath, string $mimeType = '', array $metadata = []): array
    {
        $fp = fopen($filePath, 'rb');
        if ($fp === false) {
            throw new ApiException(0, "cannot open $filePath");
        }
        $mime = $mimeType !== '' ? $mimeType : (mime_content_type($filePath) ?: 'application/octet-stream');
        $url = $this->baseUrl . self::objectPath($bucket, $key);
        $headers = [];
        if ($this->token !== null && $this->token !== '') {
            $headers[] = 'Authorization: Bearer ' . $this->token;
        }
        $headers[] = 'Content-Type: ' . $mime;
        foreach ($metadata as $k => $v) {
            $headers[] = "x-fs-meta-$k: $v";
        }
        $ch = curl_init($url);
        curl_setopt_array($ch, [
            CURLOPT_PUT => true,
            CURLOPT_INFILE => $fp,
            CURLOPT_INFILESIZE => (int) filesize($filePath),
            CURLOPT_RETURNTRANSFER => true,
            CURLOPT_TIMEOUT => (int) $this->timeout,
            CURLOPT_CONNECTTIMEOUT => 10,
            CURLOPT_HTTPHEADER => $headers,
        ]);
        $raw = curl_exec($ch);
        $status = (int) curl_getinfo($ch, CURLINFO_HTTP_CODE);
        $err = curl_error($ch);
        curl_close($ch);
        fclose($fp);
        if ($status < 200 || $status >= 300 || $err !== '') {
            $msg = '';
            $decoded = json_decode((string) $raw, true);
            if (is_array($decoded) && isset($decoded['error'])) {
                $msg = (string) $decoded['error'];
            }
            throw new ApiException($status, $msg !== '' ? $msg : ($err !== '' ? "curl error: $err" : "HTTP $status"));
        }
        $decoded = json_decode((string) $raw, true);
        return is_array($decoded) && isset($decoded['object']) ? $decoded['object'] : [];
    }

    /**
     * 分片上传 + 断点续传。传 $sessionId 可续传上次的会话。
     *
     * @param callable|null $onProgress 每传完一片回调 (done, totalChunks)
     * @return array 对象信息
     */
    public function upload(
        string $bucket,
        string $key,
        string $filePath,
        string $storageType = 'standard',
        int $chunkSize = self::DEFAULT_CHUNK_SIZE,
        ?string $sessionId = null,
        ?callable $onProgress = null
    ): array {
        $total = (int) filesize($filePath);
        $mime = mime_content_type($filePath) ?: 'application/octet-stream';
        $req = [
            'bucket' => $bucket,
            'key' => $key,
            'total_size' => $total,
            'chunk_size' => $chunkSize,
            'mime_type' => $mime,
            'storage_type' => $storageType,
        ];
        if ($sessionId !== null && $sessionId !== '') {
            $req['session_id'] = $sessionId;
        }
        $sess = $this->request('POST', '/api/v1/upload/sessions', $req);
        if (!is_array($sess) || !isset($sess['id'])) {
            throw new ApiException(0, 'create upload session failed');
        }
        $done = [];
        foreach ($sess['uploaded'] ?? [] as $p) {
            $done[(int) $p['index']] = true;
        }
        $fp = fopen($filePath, 'rb');
        if ($fp === false) {
            throw new ApiException(0, "cannot open $filePath");
        }
        $totalChunks = (int) $sess['total_chunks'];
        for ($i = 0; $i < $totalChunks; $i++) {
            if (isset($done[$i])) {
                continue; // 断点续传：跳过已传分片
            }
            fseek($fp, $i * (int) $sess['chunk_size']);
            $chunk = fread($fp, (int) $sess['chunk_size']);
            if ($chunk === false) {
                fclose($fp);
                throw new ApiException(0, "read chunk $i failed");
            }
            $this->request('PUT', "/api/v1/upload/sessions/" . rawurlencode((string) $sess['id']) . "/chunks/$i", $chunk, 'application/octet-stream');
            if ($onProgress !== null) {
                $onProgress($i + 1, $totalChunks);
            }
        }
        fclose($fp);
        $res = $this->request('POST', '/api/v1/upload/sessions/' . rawurlencode((string) $sess['id']) . '/complete');
        return is_array($res) && isset($res['object']) ? $res['object'] : [];
    }

    /**
     * 生成云厂商直传凭证（公网客户端可凭 token 直传，文件不经过网关）。
     *
     * @return array{provider: string, token: string, expires_at: string}
     */
    public function uploadToken(string $bucket, string $key, int $expiresSeconds = 900, string $storageType = 'standard'): array
    {
        $res = $this->request('POST', '/api/v1/upload-tokens', [
            'bucket' => $bucket,
            'key' => $key,
            'expires_seconds' => $expiresSeconds,
            'storage_type' => $storageType,
        ]);
        return is_array($res) ? $res : [];
    }

    // ---------- 辅助 ----------

    /** 把 "bucket/key" 字符串或数组统一成网关需要的 ref 数组。 */
    private static function ref($ref): array
    {
        if (is_array($ref)) {
            return $ref;
        }
        $parts = explode('/', (string) $ref, 2);
        if (count($parts) !== 2 || $parts[0] === '' || $parts[1] === '') {
            throw new \InvalidArgumentException("ref must be array or 'bucket/key' string");
        }
        return ['bucket' => $parts[0], 'key' => $parts[1]];
    }
}
