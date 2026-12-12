// 直传凭证页：为「不经过网关上行的公网直传」生成云厂商上传凭证。
// 七牛返回上传令牌，阿里 / 腾讯返回预签名 PUT 地址；每个凭证只对应单个 key。
import { useEffect, useState } from "react";
import { Alert, App, Button, Card, Form, Input, InputNumber, Select, Space, Typography } from "antd";
import { CopyOutlined } from "@ant-design/icons";
import { Bucket, STORAGE_OPTIONS, StorageType, UploadToken, api, listBuckets } from "../api/client";
import { copyText } from "../lib/clipboard";
import { STORAGE_HINTS } from "../lib/fileMeta";

interface CredentialFormValues {
  bucket: string;
  key: string;
  expires_seconds: number;
  storage_type: StorageType;
}

export default function CredentialsPage() {
  const { message } = App.useApp();
  const [form] = Form.useForm<CredentialFormValues>();
  const storageType = Form.useWatch<StorageType>("storage_type", form);
  const [buckets, setBuckets] = useState<Bucket[]>([]);
  const [loading, setLoading] = useState(false);
  const [result, setResult] = useState<UploadToken | null>(null);

  useEffect(() => {
    listBuckets()
      .then(setBuckets)
      .catch((e) => message.error(e.message));
  }, [message]);

  const submit = async (values: CredentialFormValues) => {
    setLoading(true);
    try {
      const data = await api<UploadToken>("/upload-tokens", { method: "POST", body: values });
      setResult(data);
      message.success("凭证已生成");
    } catch (e) {
      message.error(e instanceof Error ? e.message : "生成失败");
    } finally {
      setLoading(false);
    }
  };

  const copy = async () => {
    if (!result) return;
    try {
      await copyText(result.token);
      message.success("凭证已复制");
    } catch (e) {
      message.error(e instanceof Error ? e.message : "复制失败，请手动选择凭证后复制");
    }
  };

  return (
    <Space direction="vertical" style={{ width: "100%" }} size={16}>
      <Card size="small" title="上传凭证">
        <Alert
          type="info"
          showIcon
          style={{ marginBottom: 16 }}
          message="这个凭证是做什么的？"
          description={
            <>
              给「不经过网关的客户端直传」用：你的后端先向本网关申请一个云厂商上传凭证，再交给
              App / 网页 / 脚本客户端，客户端用云厂商自己的 SDK 直接传文件到云端。大文件上传不占网关带宽。
              每个凭证只对应一个文件（key），需按文件逐个生成；凭证过期后要重新申请。
            </>
          }
        />
        <Form form={form} layout="vertical" onFinish={submit} initialValues={{ expires_seconds: 3600, storage_type: "standard" }}>
          <Space wrap align="start" size={12}>
            <Form.Item
              name="bucket"
              label="Bucket（全局唯一名称）"
              rules={[{ required: true, message: "请选择 Bucket" }]}
              style={{ minWidth: 280 }}
            >
              <Select
                showSearch
                allowClear
                placeholder="选择已配置的 Bucket"
                optionFilterProp="label"
                options={buckets.map((b) => ({ value: b.name, label: b.name }))}
              />
            </Form.Item>
            <Form.Item
              name="key"
              label="Object Key（上传后的路径）"
              rules={[{ required: true, message: "请输入 Object Key" }]}
              style={{ minWidth: 300 }}
            >
              <Input placeholder="例如 uploads/photo.png" />
            </Form.Item>
            <Form.Item name="expires_seconds" label="有效期" style={{ width: 160 }}>
              <InputNumber min={60} max={86400} addonAfter="秒" style={{ width: "100%" }} />
            </Form.Item>
            <Form.Item
              name="storage_type"
              label="存储类型"
              extra={STORAGE_HINTS[storageType || "standard"]}
              style={{ minWidth: 200 }}
            >
              <Select
                options={STORAGE_OPTIONS.map((o) => ({ value: o.value, label: o.label }))}
                placeholder="选择存储类型"
              />
            </Form.Item>
          </Space>
          <Button type="primary" htmlType="submit" loading={loading}>
            生成凭证
          </Button>
        </Form>
      </Card>

      {result && (
        <Card size="small" title="凭证结果">
          <Space direction="vertical" style={{ width: "100%" }} size={12}>
            <Space size={16}>
              <Typography.Text>
                服务商：<Typography.Text code>{result.provider}</Typography.Text>
              </Typography.Text>
              <Typography.Text type="secondary">过期时间：{result.expires_at}</Typography.Text>
            </Space>
            <Input.TextArea className="fs-key" rows={3} value={result.token} readOnly />
            <Button icon={<CopyOutlined />} onClick={copy}>
              复制凭证
            </Button>
            <UsageHint provider={result.provider} token={result.token} />
          </Space>
        </Card>
      )}
    </Space>
  );
}

// UsageHint 按服务商给出凭证的使用方式与可直接运行的 curl 示例。
function UsageHint({ provider, token }: { provider: string; token: string }) {
  if (provider === "qiniu") {
    return (
      <Alert
        type="success"
        showIcon
        message="七牛上传令牌"
        description={
          <>
            <Typography.Paragraph style={{ marginBottom: 8 }}>
              这是七牛上传令牌（scope 已限定为该 bucket 与 key），配合七牛 SDK 的
              <Typography.Text code>upload_token</Typography.Text> 或表单上传使用：
            </Typography.Paragraph>
            <pre className="fs-key">{`curl -F "token=${token}" \\
     -F "key=<上传后的路径>" \\
     -F "file=@./your-file" \\
     https://up-z2.qiniup.com`}</pre>
            <Typography.Text type="secondary" style={{ fontSize: 12 }}>
              上传域名按服务商区域替换：z0 用 up.qiniup.com，z1 用 up-z1.qiniup.com，z2 用 up-z2.qiniup.com，as0 用
              up-as0.qiniup.com，na0 用 up-na0.qiniup.com。
            </Typography.Text>
          </>
        }
      />
    );
  }
  if (provider === "aliyun" || provider === "tencent") {
    return (
      <Alert
        type="success"
        showIcon
        message="预签名 PUT 地址"
        description={
          <>
            <Typography.Paragraph style={{ marginBottom: 8 }}>
              这是云厂商的预签名上传地址，直接用 <Typography.Text code>PUT</Typography.Text> 把文件内容发过去即可，
              无需额外鉴权头：
            </Typography.Paragraph>
            <pre className="fs-key">{`curl -X PUT -T ./your-file "${token}"`}</pre>
          </>
        }
      />
    );
  }
  return (
    <Alert
      type="warning"
      showIcon
      message="内存存储（测试）"
      description="当前 Bucket 挂在内存服务商下，该凭证只是测试占位，实际生产请使用七牛 / 阿里 / 腾讯服务商。"
    />
  );
}
