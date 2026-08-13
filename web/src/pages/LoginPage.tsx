import { useState } from "react";
import { App, Button, Card, Form, Input, Typography } from "antd";
import { CloudServerOutlined, LockOutlined, UserOutlined } from "@ant-design/icons";
import { login, setToken } from "../api/client";

export default function LoginPage() {
  const { message } = App.useApp();
  const [loading, setLoading] = useState(false);
  const submit = async (values: { username: string; password: string }) => {
    setLoading(true);
    try {
      const result = await login(values.username.trim(), values.password);
      setToken(result.token);
      window.location.hash = "#/";
      window.location.reload();
    } catch (e) {
      message.error(e instanceof Error ? e.message : "连接失败");
    } finally {
      setLoading(false);
    }
  };

  return (
    <div
      style={{
        minHeight: "100vh",
        display: "flex",
        alignItems: "center",
        justifyContent: "center",
        background: "linear-gradient(135deg, #0f172a 0%, #1e3a8a 55%, #312e81 100%)",
        position: "relative",
        overflow: "hidden",
      }}
    >
      <div
        style={{
          position: "absolute",
          width: 420,
          height: 420,
          borderRadius: "50%",
          background: "rgba(59,130,246,.28)",
          filter: "blur(90px)",
          top: -120,
          right: -80,
        }}
      />
      <div
        style={{
          position: "absolute",
          width: 340,
          height: 340,
          borderRadius: "50%",
          background: "rgba(139,92,246,.22)",
          filter: "blur(80px)",
          bottom: -100,
          left: -60,
        }}
      />
      <Card
        style={{
          width: 400,
          borderRadius: 16,
          boxShadow: "0 24px 70px rgba(2,6,23,.55)",
          zIndex: 1,
          border: "1px solid rgba(255,255,255,.12)",
        }}
      >
        <div style={{ textAlign: "center", marginBottom: 4 }}>
          <div
            style={{
              width: 58,
              height: 58,
              borderRadius: 15,
              background: "linear-gradient(135deg, #1677ff, #722ed1)",
              display: "inline-flex",
              alignItems: "center",
              justifyContent: "center",
              color: "#fff",
              fontSize: 28,
              marginBottom: 14,
              boxShadow: "0 10px 24px rgba(22,119,255,.4)",
            }}
          >
            <CloudServerOutlined />
          </div>
          <Typography.Title level={4} style={{ marginBottom: 4 }}>
            GuiCang-OMS · 归藏
          </Typography.Title>
          <Typography.Text type="secondary">
            对象存储统一管理 · 上传 / 鉴权 / 文件管理
          </Typography.Text>
        </div>
        <Form onFinish={submit} layout="vertical" size="large" style={{ marginTop: 22 }}>
          <Form.Item name="username" rules={[{ required: true, message: "请输入用户名" }]} style={{ marginBottom: 18 }}>
            <Input prefix={<UserOutlined />} placeholder="管理员用户名" autoFocus allowClear />
          </Form.Item>
          <Form.Item name="password" rules={[{ required: true, message: "请输入密码" }]} style={{ marginBottom: 22 }}>
            <Input.Password prefix={<LockOutlined />} placeholder="管理员密码" />
          </Form.Item>
          <Button
            type="primary"
            htmlType="submit"
            block
            size="large"
            loading={loading}
            style={{ height: 44, borderRadius: 8, fontSize: 16 }}
          >
            登录
          </Button>
        </Form>
      </Card>
      <Typography.Text
        style={{
          position: "absolute",
          bottom: 16,
          color: "rgba(226,232,240,.45)",
          fontSize: 12,
        }}
      >
        GuiCang-OMS 文件服务中间层 · 对接七牛云 / 阿里云 / 腾讯云
      </Typography.Text>
    </div>
  );
}
