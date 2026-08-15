"""FileService 网关 Python SDK。

纯标准库实现（urllib），无第三方依赖，Python 3.7+ 可用。

用法：
    from fileservice import Client
    c = Client(base_url="http://127.0.0.1:8080", token="sk_your-app-key"  # 或 admin token)
    c.upload("qiniu", "agent-resume", "a/b.png", "b.png")
    url = c.mint_url("qiniu", "agent-resume", "a/b.png")["url"]
"""
from __future__ import annotations

import json
import mimetypes
import os
import urllib.error
import urllib.parse
import urllib.request
from typing import Any, Dict, List, Optional

from .errors import ApiError

DEFAULT_CHUNK_SIZE = 8 * 1024 * 1024  # 8 MiB，与网关默认一致


class Client:
    def __init__(
        self,
        base_url: str = "http://127.0.0.1:8080",
        token: Optional[str] = None,
        timeout: float = 60.0,
    ):
        self.base_url = base_url.rstrip("/")
        self.token = token
        self.timeout = timeout

    # ---------- 底层请求 ----------

    def _request(
        self,
        method: str,
        path: str,
        *,
        data: Any = None,
        headers: Optional[Dict[str, str]] = None,
        raw: bool = False,
    ):
        url = self.base_url + path
        body = None
        hdrs = dict(headers or {})
        if self.token:
            hdrs.setdefault("Authorization", "Bearer " + self.token)
        if data is not None and not raw:
            body = json.dumps(data).encode("utf-8")
            hdrs.setdefault("Content-Type", "application/json")
        elif data is not None:
            body = data
            hdrs.setdefault("Content-Type", "application/octet-stream")
        req = urllib.request.Request(url, data=body, method=method, headers=hdrs)
        try:
            with urllib.request.urlopen(req, timeout=self.timeout) as resp:
                payload = resp.read()
        except urllib.error.HTTPError as e:
            try:
                msg = json.loads(e.read().decode("utf-8")).get("error", "")
            except Exception:
                msg = ""
            raise ApiError(e.code, msg or e.reason) from e
        if not payload:
            return None
        try:
            return json.loads(payload.decode("utf-8"))
        except json.JSONDecodeError:
            return payload

    # ---------- 鉴权 ----------

    def login(self, username: str, password: str) -> Dict[str, Any]:
        """用户名密码登录，返回 {token, expires_at}，并写入 self.token。"""
        res = self._request("POST", "/api/v1/admin/login", data={"username": username, "password": password})
        self.token = res["token"]
        return res

    # ---------- 配置与 Bucket ----------

    def list_buckets(self) -> List[Dict[str, Any]]:
        return self._request("GET", "/api/v1/buckets")["buckets"]

    def list_provider_buckets(self, provider: str) -> List[Dict[str, Any]]:
        return self._request("GET", f"/api/v1/providers/{provider}/buckets")["buckets"]

    def get_config(self) -> Dict[str, Any]:
        return self._request("GET", "/api/v1/admin/config")

    def put_config(self, providers: Dict[str, Any], buckets: List[Dict[str, Any]]) -> Dict[str, Any]:
        return self._request("PUT", "/api/v1/admin/config", data={"providers": providers, "buckets": buckets})

    # ---------- 文件管理 ----------

    def list_files(
        self,
        provider: str,
        bucket: str,
        prefix: str = "",
        folder: bool = True,
        marker: str = "",
        limit: int = 100,
    ) -> Dict[str, Any]:
        """列文件。folder=True 时为目录视图（该层文件 + 文件夹）。返回 {items, marker}。"""
        q = {"prefix": prefix, "folder": "1" if folder else "0", "limit": str(limit)}
        if marker:
            q["marker"] = marker
        path = f"/api/v1/buckets/{provider}/{bucket}/files?{urllib.parse.urlencode(q)}"
        return self._request("GET", path)

    def stat(self, provider: str, bucket: str, key: str) -> Dict[str, Any]:
        return self._request("GET", f"/api/v1/meta/{self._escape(provider, bucket, key)}")["object"]

    def delete(self, provider: str, bucket: str, key: str) -> Dict[str, Any]:
        """删除文件；key 以 / 结尾时递归删除文件夹。"""
        return self._request("DELETE", f"/api/v1/files/{self._escape(provider, bucket, key)}")

    def create_folder(self, provider: str, bucket: str, folder: str) -> Dict[str, Any]:
        folder = folder if folder.endswith("/") else folder + "/"
        return self._request("PUT", f"/api/v1/folders/{self._escape(provider, bucket, folder)}")

    def copy(self, src, dst) -> Dict[str, Any]:
        return self._request("POST", "/api/v1/ops/copy", data={"src": self._ref(src), "dst": self._ref(dst)})

    def move(self, src, dst) -> Dict[str, Any]:
        return self._request("POST", "/api/v1/ops/move", data={"src": self._ref(src), "dst": self._ref(dst)})

    # ---------- 下载 ----------

    def mint_url(
        self,
        provider: str,
        bucket: str,
        key: str,
        expires: Optional[int] = None,
        download: bool = False,
    ) -> Dict[str, Any]:
        """生成网关签名下载链接，返回 {url, resource, expires_at}。"""
        q = {}
        if expires:
            q["expires"] = str(expires)
        if download:
            q["download"] = "1"
        qs = ("?" + urllib.parse.urlencode(q)) if q else ""
        return self._request("GET", f"/api/v1/url/{self._escape(provider, bucket, key)}{qs}")

    def download(self, provider: str, bucket: str, key: str, dest: str, expires: Optional[int] = None) -> str:
        """生成签名链接并下载到本地文件，返回 dest 路径。"""
        url = self.mint_url(provider, bucket, key, expires=expires)["url"]
        with urllib.request.urlopen(url, timeout=self.timeout) as resp, open(dest, "wb") as f:
            while True:
                chunk = resp.read(1024 * 1024)
                if not chunk:
                    break
                f.write(chunk)
        return dest

    # ---------- 上传 ----------

    def upload_direct(
        self,
        provider: str,
        bucket: str,
        key: str,
        file_path: str,
        mime_type: Optional[str] = None,
        metadata: Optional[Dict[str, str]] = None,
    ) -> Dict[str, Any]:
        """直传（PUT 原始字节流），适合小文件。"""
        mime = mime_type or mimetypes.guess_type(file_path)[0] or "application/octet-stream"
        headers = {"Content-Type": mime}
        for k, v in (metadata or {}).items():
            headers[f"x-fs-meta-{k}"] = v
        with open(file_path, "rb") as f:
            body = f.read()
        return self._request("PUT", f"/api/v1/files/{self._escape(provider, bucket, key)}", data=body, headers=headers, raw=True)["object"]

    def upload(
        self,
        provider: str,
        bucket: str,
        key: str,
        file_path: str,
        storage_type: str = "standard",
        chunk_size: int = DEFAULT_CHUNK_SIZE,
        session_id: Optional[str] = None,
        on_progress=None,
    ) -> Dict[str, Any]:
        """分片上传 + 断点续传。传上次的 session_id 可续传；返回对象信息。"""
        total = os.path.getsize(file_path)
        mime = mimetypes.guess_type(file_path)[0] or "application/octet-stream"
        sess = self._request(
            "POST",
            "/api/v1/upload/sessions",
            data={
                "bucket": f"{provider}/{bucket}",
                "key": key,
                "total_size": total,
                "chunk_size": chunk_size,
                "mime_type": mime,
                "storage_type": storage_type,
                "session_id": session_id,
            },
        )
        uploaded = {p["index"] for p in sess.get("uploaded", [])}
        sid = sess["id"]
        with open(file_path, "rb") as f:
            for i in range(sess["total_chunks"]):
                if i in uploaded:
                    continue
                f.seek(i * chunk_size)
                data = f.read(chunk_size)
                self._request("PUT", f"/api/v1/upload/sessions/{sid}/chunks/{i}", data=data, raw=True)
                if on_progress:
                    on_progress(i + 1, sess["total_chunks"])
        return self._request("POST", f"/api/v1/upload/sessions/{sid}/complete")["object"]

    def upload_token(
        self,
        provider: str,
        bucket: str,
        key: str,
        expires_seconds: int = 900,
        storage_type: str = "standard",
    ) -> Dict[str, Any]:
        """生成云厂商直传凭证，返回 {provider, token, expires_at}。"""
        return self._request(
            "POST",
            "/api/v1/upload-tokens",
            data={
                "bucket": f"{provider}/{bucket}",
                "key": key,
                "expires_seconds": expires_seconds,
                "storage_type": storage_type,
            },
        )

    # ---------- 辅助 ----------

    @staticmethod
    def _escape(provider: str, bucket: str, key: str) -> str:
        # key 按 "/" 分段分别编码，保留目录层级（整体编码会把 "/" 变成 %2F，
        # 网关路由 {key...} 无法正确还原目录结构）。
        parts = [provider, bucket]
        parts.extend(part for part in key.split("/"))
        return "/".join(urllib.parse.quote(part, safe="") for part in parts)

    @staticmethod
    def _ref(ref) -> Dict[str, str]:
        if isinstance(ref, dict):
            return ref
        # 兼容 "provider/bucket/key" 字符串
        parts = ref.split("/", 2)
        if len(parts) != 3:
            raise ValueError("ref must be a dict or 'provider/bucket/key' string")
        return {"provider": parts[0], "bucket": parts[1], "key": parts[2]}
