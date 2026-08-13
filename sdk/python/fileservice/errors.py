"""SDK 异常定义。"""


class ApiError(Exception):
    """网关返回非 2xx 时抛出，携带 HTTP 状态码与服务端错误信息。"""

    def __init__(self, status: int, message: str):
        super().__init__(f"fileservice API error {status}: {message}")
        self.status = status
        self.message = message
