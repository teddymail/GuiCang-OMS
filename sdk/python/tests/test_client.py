# -*- coding: utf-8 -*-
"""fileservice Python SDK 离线测试。

不依赖真实网关：把 urllib.request.urlopen 替换成内存 mock，
校验 URL 构造、请求体、分片断点续传、错误处理等逻辑。

运行：python3 sdk/python/tests/test_client.py
"""
from __future__ import annotations

import io
import json
import os
import sys
import tempfile
import unittest
import urllib.error
import urllib.parse
import urllib.request

sys.path.insert(0, os.path.join(os.path.dirname(os.path.abspath(__file__)), ".."))

from fileservice import Client, ApiError  # noqa: E402

CHUNK = 8 * 1024 * 1024


class FakeResponse:
    def __init__(self, status, body):
        self.status = status
        self._body = body

    def read(self, n=-1):
        if n < 0:
            return self._body
        out, self._body = self._body[:n], self._body[n:]
        return out

    def __enter__(self):
        return self

    def __exit__(self, *a):
        return False


class FakeHTTPError(urllib.error.HTTPError):
    def __init__(self, code, body):
        super().__init__("http://x", code, "err", None, None)
        self._body = body

    def read(self):
        return self._body


class MockGateway:
    """内存 mock：按 method+前缀最长匹配返回固定响应。"""

    def __init__(self):
        self.calls = []
        self.obj_store = {}
        self.session = {"uploaded": []}
        self.handlers = {}

    def handle(self, method, prefix):
        def deco(fn):
            self.handlers[(method, prefix)] = fn
            return fn
        return deco

    def urlopen(self, req, timeout=None):
        method = req.get_method() if hasattr(req, "get_method") else "GET"
        url = req.full_url if hasattr(req, "full_url") else req
        data = getattr(req, "data", None)
        headers = getattr(req, "headers", {})
        self.calls.append((method, url, data, headers))
        for (m, p), fn in sorted(self.handlers.items(), key=lambda kv: len(kv[0][1]), reverse=True):
            if method == m and url.startswith(p):
                return fn(req)
        raise AssertionError("unexpected request: %s %s" % (method, url))

    def json(self, status, obj):
        return FakeResponse(status, json.dumps(obj).encode("utf-8"))


class TestClient(unittest.TestCase):
    def setUp(self):
        self.gw = MockGateway()
        self._install_handlers()
        urllib.request.urlopen = self.gw.urlopen
        self.c = Client("http://127.0.0.1:8080", token="admin123456")

    def _install_handlers(self):
        gw = self.gw
        gw.session_store = {"uploaded": []}

        @gw.handle("POST", "http://127.0.0.1:8080/api/v1/admin/login")
        def login(req):
            assert json.loads(req.data) == {"username": "admin", "password": "pw"}
            return gw.json(200, {"token": "T123", "app_key": "sk_test", "expires_at": "2030-01-01T00:00:00Z"})

        @gw.handle("GET", "http://127.0.0.1:8080/api/v1/buckets/demo/files")
        def list_files(req):
            return gw.json(200, {"items": [{"key": "sdk-test/a.txt", "size": 123}], "marker": ""})

        @gw.handle("GET", "http://127.0.0.1:8080/api/v1/buckets")
        def buckets(req):
            return gw.json(200, {"buckets": [{"name": "demo", "provider": "demo"}]})

        @gw.handle("GET", "http://127.0.0.1:8080/api/v1/my/buckets")
        def my_buckets(req):
            return gw.json(200, {"buckets": [{"name": "demo", "provider": "demo", "private": True, "perms": ["read", "write"]}]})

        @gw.handle("POST", "http://127.0.0.1:8080/api/v1/upload/sessions")
        def create_session(req):
            body = json.loads(req.data)
            total = body["total_size"]
            chunk = body["chunk_size"]
            n = (total + chunk - 1) // chunk
            uploaded = []
            if body.get("session_id") == "RESUME":
                uploaded = [{"index": 0, "size": chunk, "etag": "e0"}]
            resp = {"id": "S1", "bucket": body["bucket"], "key": body["key"], "total_size": total,
                    "chunk_size": chunk, "total_chunks": n, "uploaded": uploaded}
            gw.session_store = resp
            return gw.json(201, resp)

        @gw.handle("PUT", "http://127.0.0.1:8080/api/v1/upload/sessions/S1/chunks/")
        def upload_chunk(req):
            idx = int(req.full_url.rsplit("/", 1)[-1])
            gw.session_store["uploaded"].append({"index": idx, "size": len(req.data), "etag": "e%d" % idx})
            return FakeResponse(204, b"")

        @gw.handle("POST", "http://127.0.0.1:8080/api/v1/upload/sessions/S1/complete")
        def complete(req):
            return gw.json(200, {"object": {"key": "sdk-test/big.bin", "size": 123}})

        @gw.handle("PUT", "http://127.0.0.1:8080/api/v1/files/demo/")
        def put_file(req):
            key = urllib.parse.unquote(req.full_url.split("/api/v1/files/demo/")[1])
            gw.obj_store[key] = req.data
            return gw.json(200, {"object": {"key": key, "size": len(req.data)}})

        @gw.handle("GET", "http://127.0.0.1:8080/api/v1/url/demo/")
        def mint_url(req):
            key = req.full_url.split("/api/v1/url/demo/")[1]
            return gw.json(200, {"url": "http://127.0.0.1:8080/api/v1/files/demo/" + key + "?exp=1&sig=x",
                                 "resource": "/api/v1/files/demo/" + key,
                                 "expires_at": "2030-01-01T00:00:00Z"})

        @gw.handle("GET", "http://127.0.0.1:8080/api/v1/files/demo/")
        def download(req):
            req = getattr(req, "full_url", req)
            key = urllib.parse.unquote(req.split("/api/v1/files/demo/")[1].split("?")[0])
            return FakeResponse(200, gw.obj_store.get(key, b""))

        @gw.handle("DELETE", "http://127.0.0.1:8080/api/v1/files/demo/")
        def delete(req):
            return FakeResponse(204, b"")

        @gw.handle("POST", "http://127.0.0.1:8080/api/v1/upload-tokens")
        def upload_token(req):
            return gw.json(200, {"provider": "qiniu", "token": "UPTOKEN", "expires_at": "2030-01-01T00:00:00Z"})

        @gw.handle("POST", "http://127.0.0.1:8080/api/v1/ops/copy")
        def copy_op(req):
            return gw.json(200, {})

        @gw.handle("POST", "http://127.0.0.1:8080/api/v1/ops/move")
        def move_op(req):
            return gw.json(200, {})

        @gw.handle("PUT", "http://127.0.0.1:8080/api/v1/folders/demo/")
        def create_folder(req):
            key = req.full_url.split("/api/v1/folders/demo/")[1]
            return gw.json(200, {"object": {"key": key, "size": 0}})

        @gw.handle("GET", "http://127.0.0.1:8080/api/v1/meta/demo/missing.txt")
        def stat_missing(req):
            raise FakeHTTPError(404, json.dumps({"error": "object not found"}).encode("utf-8"))

    def test_escape_segments(self):
        got = Client._escape("demo", "中文 目录/a b.txt")
        want = "demo/%E4%B8%AD%E6%96%87%20%E7%9B%AE%E5%BD%95/a%20b.txt"
        self.assertEqual(got, want)

    def test_login(self):
        r = self.c.login("admin", "pw")
        self.assertEqual(r["token"], "T123")
        self.assertEqual(r["app_key"], "sk_test")
        self.assertEqual(self.c.token, "sk_test")  # 文件接口用 app_key
        self.assertEqual(self.c.admin_token, "T123")  # 管理接口用会话 Token

    def test_list(self):
        self.assertEqual(self.c.list_buckets()[0]["name"], "demo")
        items = self.c.list_files("demo", prefix="sdk-test/", folder=True)["items"]
        self.assertEqual(items[0]["key"], "sdk-test/a.txt")

    def test_list_my_buckets(self):
        buckets = self.c.list_my_buckets()
        self.assertEqual(buckets[0]["name"], "demo")
        self.assertEqual(buckets[0]["perms"], ["read", "write"])

    def test_upload_direct_chinese_key(self):
        with tempfile.NamedTemporaryFile(suffix=".txt", delete=False) as f:
            f.write(b"data")
            path = f.name
        try:
            obj = self.c.upload_direct("demo", "中文 目录/a b.txt", path, mime_type="text/plain")
        finally:
            os.unlink(path)
        self.assertEqual(obj["key"], "中文 目录/a b.txt")
        self.assertEqual(self.gw.obj_store["中文 目录/a b.txt"], b"data")

    def test_mint_url_and_download(self):
        self.gw.obj_store["a.txt"] = b"hello"
        info = self.c.mint_url("demo", "a.txt", download=True)
        self.assertEqual(set(info), {"url", "resource", "expires_at"})
        dest = tempfile.mktemp(suffix=".txt")
        try:
            self.c.download("demo", "a.txt", dest)
            with open(dest, "rb") as f:
                self.assertEqual(f.read(), b"hello")
        finally:
            os.unlink(dest)

    def test_chunked_upload_resume(self):
        with tempfile.NamedTemporaryFile(suffix=".bin", delete=False) as f:
            f.write(b"x" * (CHUNK + 10))  # 两片
            path = f.name
        progress = []
        try:
            self.c.upload("demo", "sdk-test/big.bin", path, chunk_size=CHUNK,
                          session_id="RESUME", on_progress=lambda d, t: progress.append((d, t)))
        finally:
            os.unlink(path)
        uploaded = [p["index"] for p in self.gw.session_store["uploaded"]]
        self.assertEqual(uploaded, [0, 1])  # 0 来自 RESUME，1 是本次补传
        self.assertEqual(progress, [(2, 2)])

    def test_upload_token(self):
        tok = self.c.upload_token("agent-resume", "tmp/x.png", storage_type="infrequent")
        self.assertEqual(tok["token"], "UPTOKEN")

    def test_copy_move_folder_delete(self):
        self.c.copy("demo/demo/a.txt", {"provider": "demo", "bucket": "demo", "key": "b.txt"})
        self.c.move({"provider": "demo", "bucket": "demo", "key": "a.txt"}, "demo/demo/b.txt")
        obj = self.c.create_folder("demo", "newdir")
        self.assertEqual(obj["object"]["key"], "newdir/")
        self.c.delete("demo", "sdk-test/")

    def test_api_error(self):
        with self.assertRaises(ApiError) as cm:
            self.c.stat("demo", "missing.txt")
        self.assertEqual(cm.exception.status, 404)
        self.assertIn("object not found", cm.exception.message)

    def test_ref_rejects_short_string(self):
        with self.assertRaises(ValueError):
            Client._ref("bad")


if __name__ == "__main__":
    unittest.main(verbosity=2)
