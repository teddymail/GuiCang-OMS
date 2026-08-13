#!/usr/bin/env python3
"""使用 fileservice Python SDK 的完整示例（直接 import 包）。

安装（任选其一）：
  pip install -e ./sdk/python            # 本仓库内开发安装
  pip install fileservice-sdk            # 发布到 PyPI 后

用法：
  FS_BASE_URL=http://127.0.0.1:8080 FS_ADMIN_TOKEN=xxx FS_BUCKET=demo/demo \
      python3 examples/python/upload.py ./some-file.bin
"""
import os
import sys

from fileservice import Client


def main() -> None:
    base = os.environ.get("FS_BASE_URL", "http://127.0.0.1:8080")
    token = os.environ.get("FS_ADMIN_TOKEN", "change-me-admin-token")
    bucket = os.environ.get("FS_BUCKET", "demo/demo")  # 格式：provider/bucket
    file_path = sys.argv[1] if len(sys.argv) > 1 else ""
    if not file_path or not os.path.isfile(file_path):
        print(__doc__)
        sys.exit(2)

    provider, _, bucket_name = bucket.partition("/")
    key = os.path.basename(file_path)

    c = Client(base, token=token)

    # 分片上传 + 断点续传（中断后把返回值里的 session_id 存下来，
    # 下次调用 upload(..., session_id=...) 即可跳过已传分片）
    obj = c.upload(
        provider, bucket_name, key, file_path,
        on_progress=lambda done, total: print(f"progress: {done}/{total}"),
    )
    print("uploaded:", obj["key"], obj["size"], "bytes")

    # 签名下载链接（bucket 为私有时必须走签名，且链接带有效期）
    url = c.mint_url(provider, bucket_name, key, download=True)["url"]
    print("signed url:", url)


if __name__ == "__main__":
    main()
