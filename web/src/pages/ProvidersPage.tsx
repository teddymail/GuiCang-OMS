// 服务商管理页:维护服务商(七牛 / 阿里 / 腾讯 / 内存)与其下的 Bucket。
// 每次变更立即保存;表单弹窗拆到 src/components,元数据在 src/lib/providerMeta。
import { useEffect, useState } from "react";
import { App, Button, Card, Form, Space, Table, Tag, Typography } from "antd";
import type { ColumnsType } from "antd/es/table";
import { PlusOutlined, ReloadOutlined } from "@ant-design/icons";
import {
  BucketConfig, BucketInfo, ProviderType, SystemConfig,
  getSystemConfig, listProviderBuckets, saveSystemConfig,
} from "../api/client";
import BucketFormModal from "../components/BucketFormModal";
import ProviderFormModal from "../components/ProviderFormModal";
import {
  PROVIDER_META, ProviderFormValues, ProviderRow, BucketFormValues,
} from "../lib/providerMeta";

export default function ProvidersPage() {
  const { message, modal } = App.useApp();
  const [config, setConfig] = useState<SystemConfig>({ providers: {}, buckets: [] });
  const [discovered, setDiscovered] = useState<Record<string, BucketInfo[]>>({});
  const [loading, setLoading] = useState(false);
  const [saving, setSaving] = useState(false);
  const [fetchingBuckets, setFetchingBuckets] = useState(false);

  const [providerModalOpen, setProviderModalOpen] = useState(false);
  const [editingProvider, setEditingProvider] = useState<string | undefined>(undefined);
  const [providerForm] = Form.useForm<ProviderFormValues>();

  const [bucketProvider, setBucketProvider] = useState<string>("");
  const [editingBucket, setEditingBucket] = useState<string | undefined>(undefined);
  const [bucketModalOpen, setBucketModalOpen] = useState(false);
  const [bucketForm] = Form.useForm<BucketFormValues>();

  const load = async () => {
    setLoading(true);
    try {
      setConfig(await getSystemConfig());
    } catch (e) {
      message.error((e as Error).message);
    } finally {
      setLoading(false);
    }
  };

  useEffect(() => {
    load();
  }, []); // eslint-disable-line react-hooks/exhaustive-deps

  // saveConfig persists the full provider/bucket configuration to the
  // server. Every mutation on this page saves immediately, so there is
  // no separate "save" step that can be forgotten.
  const saveConfig = async (next: SystemConfig): Promise<boolean> => {
    setSaving(true);
    try {
      const applied = await saveSystemConfig(next);
      setConfig(applied);
      return true;
    } catch (e) {
      message.error((e as Error).message);
      return false;
    } finally {
      setSaving(false);
    }
  };

  // fetchBuckets asks the cloud account for its real bucket list and
  // caches it for the "新增 Bucket" picker. Providers without listing
  // support (memory) are skipped silently.
  const fetchBuckets = async (name: string) => {
    setFetchingBuckets(true);
    try {
      const buckets = await listProviderBuckets(name);
      setDiscovered((prev) => ({ ...prev, [name]: buckets }));
      if (buckets.length > 0) {
        message.success(`服务商 ${name} 发现 ${buckets.length} 个 Bucket`);
      }
    } catch (e) {
      // 501 = 该服务商类型不支持拉取(如内存存储),不是错误。
      const msg = e instanceof Error ? e.message : "";
      if (msg !== "operation not supported by provider") {
        message.warning(`拉取 ${name} 的 Bucket 列表失败:${msg || "未知错误"}`);
      }
    } finally {
      setFetchingBuckets(false);
    }
  };

  const openProviderModal = (name?: string) => {
    setEditingProvider(name);
    providerForm.resetFields();
    if (name) {
      const p = config.providers[name];
      providerForm.setFieldsValue({ ...p, name, type: p.type });
    } else {
      providerForm.setFieldsValue({ type: "qiniu", use_https: true });
    }
    setProviderModalOpen(true);
  };

  const submitProvider = async (values: ProviderFormValues) => {
    const name = editingProvider ?? values.name!;
    const providers = { ...config.providers };
    let buckets = config.buckets;
    if (editingProvider && editingProvider !== name) {
      // Renaming a provider rewrites bucket references too.
      buckets = config.buckets.map((b) => (b.provider === editingProvider ? { ...b, provider: name } : b));
    }
    if (editingProvider) {
      delete providers[editingProvider];
    }
    providers[name] = {
      type: values.type,
      access_key: values.access_key,
      secret_key: values.secret_key,
      secret_id: values.secret_id,
      region_id: values.region_id,
      use_https: values.use_https,
      internal: values.internal,
      endpoint: values.endpoint,
      custom_domain: values.custom_domain,
    };
    if (await saveConfig({ providers, buckets })) {
      setProviderModalOpen(false);
      message.success(editingProvider ? "服务商已更新并保存" : "服务商已添加并保存");
      if (providers[name].type !== "memory") {
        void fetchBuckets(name);
      }
    }
  };

  const deleteProvider = (name: string) => {
    const usedBy = config.buckets.filter((b) => b.provider === name).map((b) => b.name);
    if (usedBy.length > 0) {
      message.error(`服务商 ${name} 下还有 ${usedBy.length} 个 Bucket,请先删除这些 Bucket`);
      return;
    }
    modal.confirm({
      title: `删除服务商 ${name}?`,
      content: "删除后立即生效,该服务商下的 Bucket 将无法继续访问。",
      okText: "删除",
      okButtonProps: { danger: true },
      cancelText: "取消",
      onOk: async () => {
        const providers = { ...config.providers };
        delete providers[name];
        if (await saveConfig({ ...config, providers })) {
          message.success("服务商已删除并保存");
        }
      },
    });
  };

  const openBucketModal = (providerName: string, bucketName?: string) => {
    setBucketProvider(providerName);
    setEditingBucket(bucketName);
    bucketForm.resetFields();
    if (bucketName) {
      const b = config.buckets.find((x) => x.provider === providerName && x.name === bucketName);
      if (b) {
        bucketForm.setFieldsValue({ ...b, private: b.private === undefined ? true : b.private });
      }
    } else {
      bucketForm.setFieldsValue({ private: true });
    }
    setBucketModalOpen(true);
  };

  const submitBucket = async (values: BucketFormValues) => {
    const next: BucketConfig = {
      name: values.name,
      provider: bucketProvider,
      remote_name: values.remote_name?.trim() || undefined,
      domain: values.domain,
      private: values.private === undefined ? true : values.private,
      allowed_referers: values.allowed_referers,
    };
    const buckets = config.buckets.filter((b) => !(b.provider === bucketProvider && b.name === editingBucket));
    if (await saveConfig({ ...config, buckets: [...buckets, next] })) {
      setBucketModalOpen(false);
      message.success(editingBucket ? "Bucket 已更新并保存" : "Bucket 已添加并保存");
    }
  };

  const deleteBucket = (providerName: string, bucketName: string) => {
    modal.confirm({
      title: `删除 Bucket ${providerName}/${bucketName}?`,
      content: "删除后立即生效,该 Bucket 的文件将无法通过网关访问。",
      okText: "删除",
      okButtonProps: { danger: true },
      cancelText: "取消",
      onOk: async () => {
        const ok = await saveConfig({
          ...config,
          buckets: config.buckets.filter((b) => !(b.provider === providerName && b.name === bucketName)),
        });
        if (ok) {
          message.success("Bucket 已删除并保存");
        }
      },
    });
  };

  const providerNames = Object.keys(config.providers);
  const providers: ProviderRow[] = providerNames.map((name) => ({
    name,
    ...config.providers[name],
    buckets: config.buckets.filter((b) => b.provider === name),
  }));

  const bucketColumns = (providerName: string): ColumnsType<BucketConfig> => [
    { title: "Bucket 名称", dataIndex: "name", width: 200, render: (v: string) => <Typography.Text strong>{v}</Typography.Text> },
    { title: "真实桶名", dataIndex: "remote_name", width: 160, render: (v: string, b) => <Typography.Text code>{v || b.name}</Typography.Text> },
    { title: "下载域名", dataIndex: "domain", ellipsis: true, render: (v?: string) => v || "-" },
    { title: "私密", dataIndex: "private", width: 90, render: (v?: boolean) => (v === false ? <Tag color="green">公开</Tag> : <Tag color="red">私有</Tag>) },
    {
      title: "Referer 白名单", dataIndex: "allowed_referers", width: 200,
      render: (v?: string[]) => (v && v.length ? v.map((x) => <Tag key={x}>{x}</Tag>) : "-"),
    },
    {
      title: "操作", width: 140,
      render: (_: unknown, b: BucketConfig) => (
        <Space size={4}>
          <a onClick={() => openBucketModal(providerName, b.name)}>编辑</a>
          <a style={{ color: "#ff4d4f" }} onClick={() => deleteBucket(providerName, b.name)}>删除</a>
        </Space>
      ),
    },
  ];

  const providerColumns: ColumnsType<ProviderRow> = [
    { title: "服务商名称", dataIndex: "name", width: 160, render: (v: string) => <Typography.Text strong>{v}</Typography.Text> },
    {
      title: "类型", dataIndex: "type", width: 140,
      render: (v: ProviderType) => <Tag color={PROVIDER_META[v]?.color}>{PROVIDER_META[v]?.label || v}</Tag>,
    },
    { title: "Region", dataIndex: "region_id", width: 170, render: (v?: string) => v || "-" },
    { title: "Endpoint / 自定义域名", ellipsis: true, render: (_: unknown, p: ProviderRow) => p.custom_domain || p.endpoint || "-" },
    { title: "HTTPS", dataIndex: "use_https", width: 80, render: (v?: boolean) => (v ? <Tag color="blue">是</Tag> : <Tag>否</Tag>) },
    {
      title: "内网",
      dataIndex: "internal",
      width: 70,
      render: (v?: boolean) => (v ? <Tag color="green">内网</Tag> : <Tag>公网</Tag>),
    },
    { title: "Buckets", dataIndex: "buckets", width: 90, render: (v: BucketConfig[]) => <Tag color="geekblue">{v.length}</Tag> },
    {
      title: "操作", width: 140,
      render: (_: unknown, p: ProviderRow) => (
        <Space size={4}>
          <a onClick={() => openProviderModal(p.name)}>编辑</a>
          <a style={{ color: "#ff4d4f" }} onClick={() => deleteProvider(p.name)}>删除</a>
        </Space>
      ),
    },
  ];

  return (
    <Space direction="vertical" style={{ width: "100%" }} size={16}>
      <Card size="small" title="服务商管理" extra={
        <Space>
          <Button icon={<ReloadOutlined />} onClick={load} disabled={loading}>重新加载</Button>
        </Space>
      }>
        <Typography.Paragraph type="secondary" style={{ marginBottom: 0 }}>
          一个服务商(七牛云 / 阿里云 / 腾讯云 / 内存)下可以挂 N 个 Bucket,定位标识为
          <Typography.Text code>服务商名/bucket名</Typography.Text>。所有修改
          <Typography.Text strong>立即保存</Typography.Text>
          并生效(写入服务端 <Typography.Text code>data/config.json</Typography.Text>),无需额外点击保存。所有 Bucket
          默认私有,下载必须经过网关签名。
        </Typography.Paragraph>
      </Card>

      <Card
        size="small"
        title={`服务商 (${providerNames.length})`}
        extra={<Button type="primary" icon={<PlusOutlined />} onClick={() => openProviderModal()}>新增服务商</Button>}
      >
        <Table
          rowKey="name"
          size="small"
          loading={loading}
          pagination={false}
          dataSource={providers}
          columns={providerColumns}
          expandable={{
            expandedRowRender: (p) => (
              <Card
                size="small"
                title={`${p.name} 下的 Buckets (${p.buckets.length})`}
                extra={
                  <Button size="small" type="primary" icon={<PlusOutlined />} onClick={() => openBucketModal(p.name)}>
                    新增 Bucket
                  </Button>
                }
                style={{ background: "#fafafa" }}
              >
                <Table
                  rowKey="name"
                  size="small"
                  pagination={false}
                  dataSource={p.buckets}
                  columns={bucketColumns(p.name)}
                  locale={{ emptyText: "该服务商下还没有 Bucket,点击「新增 Bucket」添加" }}
                />
              </Card>
            ),
          }}
        />
      </Card>

      <ProviderFormModal
        open={providerModalOpen}
        editing={editingProvider}
        form={providerForm}
        saving={saving}
        onCancel={() => setProviderModalOpen(false)}
        onSubmit={submitProvider}
      />

      <BucketFormModal
        open={bucketModalOpen}
        provider={bucketProvider}
        editing={editingBucket}
        form={bucketForm}
        saving={saving}
        fetching={fetchingBuckets}
        discovered={discovered[bucketProvider]}
        config={config}
        onCancel={() => setBucketModalOpen(false)}
        onFetch={() => fetchBuckets(bucketProvider)}
        onSubmit={submitBucket}
      />
    </Space>
  );
}
