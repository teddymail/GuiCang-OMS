// 服务商表单弹窗:新增 / 编辑七牛、阿里、腾讯、内存服务商。
// 表单实例由父页持有并在打开时预填,提交后由父页负责保存与刷新 Bucket 列表。
import { AutoComplete, Form, Input, Modal, Select, Switch, Typography } from "antd";
import type { FormInstance } from "antd";
import type { ProviderType } from "../api/client";
import {
  NAME_RULE, PROVIDER_META, PROVIDER_TYPES, REGION_OPTIONS, REGION_PLACEHOLDER,
  ProviderFormValues,
} from "../lib/providerMeta";

export interface ProviderFormModalProps {
  open: boolean;
  editing?: string;
  form: FormInstance<ProviderFormValues>;
  saving: boolean;
  onCancel: () => void;
  onSubmit: (values: ProviderFormValues) => Promise<void>;
}

export default function ProviderFormModal({ open, editing, form, saving, onCancel, onSubmit }: ProviderFormModalProps) {
  const providerType = Form.useWatch<ProviderType>("type", form);

  const sharedFields = (
    <>
      <Form.Item
        name="region_id"
        label="Region / 区域"
        extra={providerType === "qiniu" ? "留空则自动探测" : "选择控制台里 Bucket 所属区域,配了自定义域名(CNAME)时可留空"}
      >
        <AutoComplete
          allowClear
          options={providerType && providerType !== "memory" ? REGION_OPTIONS[providerType] : undefined}
          placeholder={providerType && providerType !== "memory" ? REGION_PLACEHOLDER[providerType] : "选择区域"}
        />
      </Form.Item>
      <Form.Item name="use_https" label="HTTPS 访问" valuePropName="checked">
        <Switch />
      </Form.Item>
      <Form.Item
        name="internal"
        label="内网模式(部署在云主机时开启)"
        valuePropName="checked"
        extra="开启后使用云厂商内网 Endpoint(阿里 internal / 腾讯 tencentcos.cn),免公网流量、更快更安全;七牛自动就近机房"
      >
        <Switch />
      </Form.Item>
      <Form.Item
        name="secret_key"
        label="SecretKey"
        rules={providerType === "memory" ? [] : [{ required: true, message: "请输入 SecretKey" }]}
      >
        <Input.Password placeholder={providerType === "tencent" ? "腾讯云 SecretKey" : "云厂商 SecretKey"} />
      </Form.Item>
    </>
  );

  const handleOk = async () => {
    let values: ProviderFormValues;
    try {
      values = await form.validateFields();
    } catch {
      return; // 校验错误由表单展示
    }
    await onSubmit(values);
  };

  return (
    <Modal
      title={editing ? `编辑服务商 ${editing}` : "新增服务商"}
      open={open}
      onOk={handleOk}
      onCancel={onCancel}
      confirmLoading={saving}
      okText="确定"
      cancelText="取消"
      destroyOnClose
    >
      <Form form={form} layout="vertical" initialValues={{ use_https: true }}>
        <Form.Item
          name="name"
          label="服务商名称"
          rules={[{ required: true, message: "请输入服务商名称" }, NAME_RULE]}
          hidden={!!editing}
        >
          <Input placeholder="例如 my-qiniu / my-oss" disabled={!!editing} />
        </Form.Item>
        <Form.Item
          name="type"
          label="服务商类型"
          rules={[{ required: true, message: "请选择服务商类型" }]}
          hidden={!!editing}
        >
          <Select
            options={PROVIDER_TYPES.map((t) => ({ value: t, label: PROVIDER_META[t].label }))}
            placeholder="选择云厂商"
            disabled={!!editing}
          />
        </Form.Item>
        {providerType && providerType !== "memory" && (
          <Typography.Paragraph type="secondary" style={{ marginTop: 8 }}>
            {PROVIDER_META[providerType].hint}
          </Typography.Paragraph>
        )}
        {providerType === "tencent" && (
          <>
            <Form.Item name="secret_id" label="SecretId" rules={[{ required: true, message: "请输入 SecretId" }]}>
              <Input.Password placeholder="腾讯云 SecretId" />
            </Form.Item>
            <Form.Item name="access_key" label="AccessKey(可选,等价于 SecretId)">
              <Input.Password placeholder="与 SecretId 二选一" />
            </Form.Item>
          </>
        )}
        {(providerType === "qiniu" || providerType === "aliyun") && (
          <Form.Item name="access_key" label="AccessKey" rules={[{ required: true, message: "请输入 AccessKey" }]}>
            <Input.Password placeholder="云厂商 AccessKey" />
          </Form.Item>
        )}
        {providerType === "memory" && (
          <Typography.Paragraph type="secondary">内存存储无需任何凭证,适合本地测试。</Typography.Paragraph>
        )}
        {(providerType === "qiniu" || providerType === "aliyun" || providerType === "tencent") && sharedFields}
        {(providerType === "aliyun" || providerType === "tencent") && (
          <>
            <Form.Item name="endpoint" label="Endpoint">
              <Input placeholder="阿里云: aliyuncs.com 后缀; 腾讯云: cos.{region}.myqcloud.com" />
            </Form.Item>
            <Form.Item name="custom_domain" label="自定义域名(CNAME)">
              <Input placeholder="例如 cdn.example.com,留空使用默认 Endpoint" />
            </Form.Item>
          </>
        )}
      </Form>
    </Modal>
  );
}
