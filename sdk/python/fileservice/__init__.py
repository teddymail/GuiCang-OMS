"""FileService 网关 Python SDK（纯标准库实现）。"""

from .client import Client, DEFAULT_CHUNK_SIZE
from .errors import ApiError

__all__ = ["Client", "ApiError", "DEFAULT_CHUNK_SIZE"]
__version__ = "0.1.0"
