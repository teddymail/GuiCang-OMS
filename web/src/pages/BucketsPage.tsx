import { useEffect, useState } from "react";
import { useNavigate } from "react-router-dom";
import { App, Card, Space, Table, Tag, Typography } from "antd";
import { Bucket, api } from "../api/client";

export default function BucketsPage() {
  const { message } = App.useApp();
  const [buckets, setBuckets] = useState<Bucket[]>([]);
  const [loading, setLoading] = useState(false);
  const navigate = useNavigate();

  useEffect(() => {
    setLoading(true);
    api<{ buckets: Bucket[] }>("/buckets")
      .then((d) => setBuckets(d.buckets || []))
      .catch((e) => message.error(e.message))
      .finally(() => setLoading(false));
  }, [message]);

  const columns = [
    { title: "服务商", dataIndex: "provider", width: 140, render: (v: string) => <Tag color="blue">{v}</Tag> },
    { title: "Bucket", dataIndex: "name", render: (v: string) => <Typography.Text strong>{v}</Typography.Text> },
    { title: "下载域名", dataIndex: "domain", width: 260, ellipsis: true, render: (v?: string) => <span className="fs-key">{v || "-"}</span> },
    {
      title: "私密",
      dataIndex: "private",
      width: 90,
      render: (v: boolean) => (v ? <Tag color="red">私有</Tag> : <Tag color="green">公开</Tag>),
    },
    {
      title: "操作",
      width: 140,
      render: (_: unknown, row: Bucket) => (
        <a onClick={() => navigate(`/buckets/${encodeURIComponent(row.provider)}/${encodeURIComponent(row.name)}`)}>
          进入文件管理
        </a>
      ),
    },
  ];

  return (
    <Card title="Buckets" size="small">
      <Space direction="vertical" style={{ width: "100%" }}>
        <Typography.Text type="secondary">
          点击 Bucket 进入文件管理；所有 Bucket 默认私有，下载需经过网关签名。
        </Typography.Text>
        <Table rowKey="name" size="small" loading={loading} columns={columns} dataSource={buckets} pagination={false} />
      </Space>
    </Card>
  );
}
