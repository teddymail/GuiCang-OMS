// Bucket 表单弹窗:新增 / 编辑某个服务商下的 Bucket,支持从账号已发现的
// Bucket 列表快速选择(自动带出下载域名)。
import { Button, Form, Input, Modal, Select, Switch, Typography } from "antd";
import type { FormInstance } from "antd";
import { ReloadOutlined } from "@ant-design/icons";
import type { BucketInfo, SystemConfig } from "../api/client";
import { BucketFormValues, NAME_RULE } from "../lib/providerMeta";

export interface BucketFormModalProps {
  open: boolean;
  provider: string;
  editing?: string;
  form: FormInstance<BucketFormValues>;
  saving: boolean;
  fetching: boolean;
  discovered: BucketInfo[];
  config: SystemConfig;
  onCancel: () => void;
  onFetch: () => void;
  onSubmit: (values: BucketFormValues) => Promise<void>;
}

export default function BucketFormModal({ open, provider, editing, form, saving, fetching, discovered, config, onCancel, onFetch, onSubmit }: BucketFormModalProps) {
  const handleOk = async () => {
    let values: BucketFormValues;
    try {
      values = await form.validateFields();
    } catch {
      return; // 校验错误由表单展示
    }
    await onSubmit(values);
  };

  return (
    <Modal
      title={editing ? `编辑 Bucket ${provider}/${editing}` : `新增 Bucket（${provider}）`}
      open={open}
      onOk={handleOk}
      onCancel={onCancel}
      confirmLoading={saving}
      okText="确定"
      cancelText="取消"
      destroyOnClose
    >
      <Form form={form} layout="vertical">
        {provider && config.providers[provider]?.type !== "memory" && (
          <>
            <div style={{ display: "flex", gap: 8, marginBottom: 12 }}>
              <Select
                style={{ flex: 1 }}
                placeholder="从账号 Bucket 列表选择(可刷新)"
                showSearch
                optionFilterProp="label"
                options={(discovered || []).map((b) => ({
                  value: b.name,
                  label: `${b.name}${b.region ? `（${b.region}）` : ""}${b.domain ? ` · ${b.domain}` : ""}`,
                }))}
                onChange={(v) => {
                  const info = (discovered || []).find((x) => x.name === v);
                  // 命名约定:系统内名称 = 服务商-真实桶名,保证全局唯一;
                  // 云厂商真实桶名记到 remote_name。
                  form.setFieldValue("name", `${provider}-${v}`);
                  form.setFieldValue("remote_name", v);
                  if (info?.domain) form.setFieldValue("domain", info.domain);
                }}
              />
              <Button icon={<ReloadOutlined />} loading={fetching} onClick={onFetch}>
                刷新
              </Button>
            </div>
            {(!discovered || discovered.length === 0) && (
              <Typography.Paragraph type="secondary" style={{ fontSize: 12, marginTop: -8 }}>
                尚未拉取到 Bucket 列表,可点击「刷新」重新获取,或直接手动填写。
              </Typography.Paragraph>
            )}
          </>
        )}
        <Form.Item
          name="name"
          label="Bucket 名称（全局唯一，API 使用此名称）"
          rules={[{ required: true, message: "请输入 Bucket 名称" }, NAME_RULE]}
          extra={
            <>
              上游只认这个名称，服务商在内部解析。建议用
              <Typography.Text code>服务商-真实桶名</Typography.Text>
              格式，例如 <Typography.Text code>qiniu-agent-resume</Typography.Text>。
            </>
          }
        >
          <Input placeholder="例如 qiniu-agent-resume" disabled={!!editing} />
        </Form.Item>
        <Form.Item
          name="remote_name"
          label="云厂商真实桶名（可选）"
          rules={[{ pattern: /^[a-zA-Z0-9._-]{1,128}$/, message: "仅支持字母、数字、点、横线、下划线" }]}
          extra="留空则使用上方的 Bucket 名称。例如名称 qiniu-agent-resume、真实桶名 agent-resume"
        >
          <Input placeholder="例如 agent-resume" />
        </Form.Item>
        <Form.Item
          name="domain"
          label="下载域名(可选)"
          extra={
            provider === "qiniu" && config.providers[provider]?.type === "qiniu"
              ? "七牛测试域名有规律: <bucket>.s3.<区域>.qiniucs.com,从账号列表选择后自动带出,可改为 CDN 域名"
              : "留空时网关自动按服务商规则拼接;私有 Bucket 建议填写下载域名"
          }
        >
          <Input placeholder="例如 https://cdn.example.com,私有 Bucket 签名需要域名" />
        </Form.Item>
        <Form.Item name="private" label="私密(默认开启)" valuePropName="checked" extra="开启后所有下载都需网关签名 URL,文件完全私密">
          <Switch />
        </Form.Item>
        <Form.Item name="allowed_referers" label="Referer 白名单(可选)">
          <Select mode="tags" placeholder="输入域名后回车,例如 *.example.com" open={false} suffixIcon={null} />
        </Form.Item>
      </Form>
    </Modal>
  );
}
