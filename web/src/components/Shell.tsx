import { ReactNode } from "react";
import { useNavigate } from "react-router-dom";
import { Avatar, Dropdown, Layout, Menu, Typography, Space } from "antd";
import { FolderOutlined, CloudUploadOutlined, KeyOutlined, LogoutOutlined, DatabaseOutlined, SettingOutlined } from "@ant-design/icons";
import { clearToken, getUsername } from "../api/client";

const { Header, Sider, Content } = Layout;

export default function Shell({ children }: { children: ReactNode }) {
  const navigate = useNavigate();
  const items = [
    { key: "/", icon: <DatabaseOutlined />, label: "Buckets" },
    { key: "/credentials", icon: <CloudUploadOutlined />, label: "上传凭证" },
    { key: "/keys", icon: <KeyOutlined />, label: "接入密钥" },
    { key: "/providers", icon: <SettingOutlined />, label: "服务商管理" },
  ];
  const go = (key: string) => navigate(key);
  return (
    <Layout style={{ minHeight: "100vh" }}>
      <Sider theme="light" width={200}>
        <div style={{ padding: 16, fontWeight: 600, fontSize: 15 }}>📦 GuiCang-OMS · 归藏</div>
        <Menu mode="inline" items={items} defaultSelectedKeys={["/"]} onClick={(e) => go(e.key)} />
      </Sider>
      <Layout>
        <Header style={{ background: "#fff", display: "flex", alignItems: "center", gap: 8, paddingInline: 24 }}>
          <FolderOutlined />
          <Typography.Text type="secondary" className="fs-key">后台管理</Typography.Text>
          <div style={{ flex: 1 }} />
          <Dropdown
            menu={{
              items: [
                {
                  key: "logout",
                  icon: <LogoutOutlined />,
                  label: "退出登录",
                  danger: true,
                  onClick: () => {
                    clearToken();
                    window.location.hash = "#/";
                    window.location.reload();
                  },
                },
              ],
            }}
            placement="bottomRight"
          >
            <Space style={{ cursor: "pointer", padding: "0 4px" }}>
              <Avatar size={34} style={{ backgroundColor: "#1677ff", color: "#fff", fontWeight: 600, fontSize: 15 }}>
                {(getUsername() || "A").slice(0, 1).toUpperCase()}
              </Avatar>
              <Typography.Text strong>{getUsername()}</Typography.Text>
            </Space>
          </Dropdown>
        </Header>
        <Content style={{ padding: 24 }}>{children}</Content>
      </Layout>
    </Layout>
  );
}
