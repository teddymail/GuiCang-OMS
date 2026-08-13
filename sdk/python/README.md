# fileservice-sdk（Python）

云存储文件网关的 Python SDK，纯标准库实现，无第三方依赖。

## 安装

```bash
pip install -e ./sdk/python     # 本地开发安装
# 发布后：pip install fileservice-sdk
```

## 使用

```python
from fileservice import Client

c = Client("http://127.0.0.1:8080", token="your-admin-token")

# 上传（分片 + 断点续传）
c.upload("qiniu", "agent-resume", "dir/big.mp4", "big.mp4", storage_type="standard")

# 直传小文件
c.upload_direct("demo", "demo", "photo.jpg", "photo.jpg")

# 签名下载链接
url = c.mint_url("qiniu", "agent-resume", "dir/big.mp4", download=True)["url"]

# 下载到本地
c.download("qiniu", "agent-resume", "dir/big.mp4", "big.mp4")

# 文件管理
c.list_files("qiniu", "agent-resume", prefix="dir/", folder=True)
c.delete("qiniu", "agent-resume", "dir/big.mp4")
c.create_folder("qiniu", "agent-resume", "newdir")
c.copy(("qiniu", "agent-resume", "a.txt"), ("qiniu", "agent-resume", "b.txt"))

# 直传凭证（公网客户端直传云厂商）
print(c.upload_token("qiniu", "agent-resume", "up/x.bin")["token"])
```

详细方法见 `fileservice/client.py` 的 docstring。

## 测试

```bash
python3 sdk/python/tests/test_client.py   # 离线测试，无需真实网关
```
