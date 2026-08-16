// 接入密钥管理页：为外部系统签发受控的访问密钥（sk_xxx）。
// 每把密钥绑定若干 服务商/bucket 与权限（读 / 写 / 删 / 管理），
// 外部系统用 Authorization: Bearer <sk_xxx> 调用文件接口，
// 不再需要把完整的 Admin Token 交给第三方。
import { useEffect, useState } from "react";
import {
  Alert, App, Button, Card, DatePicker, Form, Input, Modal, Popconfirm, Select, Space, Switch, Table, Tag, Tooltip, Typography,
} from "antd";
import type { ColumnsType } from "antd/es/table";
import { CopyOutlined, DeleteOutlined, EditOutlined, KeyOutlined, PlusOutlined, ReloadOutlined } from "@ant-design/icons";
import dayjs, { Dayjs } from "dayjs";
import {
  AppKey, AppKeyBucketPerm, AppKeyInput, PERM_OPTIONS, Bucket,
  createAppKey, deleteAppKey, listAppKeys, listBuckets, updateAppKey,
} from "../api/client";

const PERM_LABELS: Record<string, string> = Object.fromEntries(
  PERM_OPTIONS.map((o) => [o.value, o.value])
);

interface KeyFormValues {
  name: string;
  enabled: boolean;
  buckets: AppKeyBucketPerm[];
  expires_at?: Dayjs;
}

export default function AppKeysPage() {
  const { message } = App.useApp();
  const [form] = Form.useForm<KeyFormValues>();
  const [keys, setKeys] = useState<AppKey[]>([]);
  const [buckets, setBuckets] = useState<Bucket[]>([]);
  const [loading, setLoading] = useState(false);
  const [modalOpen, setModalOpen] = useState(false);
  const [editing, setEditing] = useState<AppKey | undefined>(undefined);
  const [saving, setSaving] = useState(false);
  const [newSecret, setNewSecret] = useState<string | null>(null);

  const load = async () => {
    setLoading(true);
    try {
      setKeys(await listAppKeys());
    } catch (e) {
      message.error((e as Error).message);
    } finally {
      setLoading(false);
    }
  };

  useEffect(() => {
    load();
    listBuckets()
      .then(setBuckets)
      .catch((e) => message.error(e.message));
  }, []); // eslint-disable-line react-hooks/exhaustive-deps

  const openCreate = () => {
    setEditing(undefined);
    setNewSecret(null);
    form.resetFields();
    form.setFieldsValue({
      enabled: true,
      buckets: [{ bucket: undefined as unknown as string, perms: ["read"] }],
    });
    setModalOpen(true);
  };

  const openEdit = (k: AppKey) => {
    setEditing(k);
    setNewSecret(null);
    form.setFieldsValue({
      name: k.name,
      enabled: k.enabled,
      buckets: k.buckets.map((b) => ({ ...b, perms: [...b.perms] })),
      expires_at: k.expires_at ? dayjs(k.expires_at) : undefined,
    });
    setModalOpen(true);
  };

  const submit = async (values: KeyFormValues) => {
    setSaving(true);
    try {
      const input: AppKeyInput = {
        name: values.name.trim(),
        enabled: values.enabled,
        buckets: (values.buckets || []).map((b) => ({ bucket: b.bucket, perms: b.perms })),
        expires_at: values.expires_at ? values.expires_at.toISOString() : null,
      };
      if (editing) {
        await updateAppKey(editing.id, input);
        message.success("密钥已更新");
      } else {
        const res = await createAppKey(input);
        setNewSecret(res.secret);
        message.success("密钥已创建，请立即保存明文密钥");
      }
      setModalOpen(false);
      load();
    } catch (e) {
      message.error((e as Error).message);
    } finally {
      setSaving(false);
    }
  };

  const remove = async (id: string) => {
    try {
      await deleteAppKey(id);
      message.success("密钥已删除");
      load();
    } catch (e) {
      message.error((e as Error).message);
    }
  };

  const columns: ColumnsType<AppKey> = [
    {
      title: "名称",
      dataIndex: "name",
      render: (name: string, k) => (
        <Space direction="vertical" size={0}>
          <Typography.Text strong>{name}</Typography.Text>
          <Tooltip title="密钥 ID（ak_xxx）仅用于后台标识，不能作为 Bearer Token 调用文件接口">
            <Typography.Text code type="secondary" style={{ fontSize: 12 }}>
              {k.id}（仅标识）
            </Typography.Text>
          </Tooltip>
        </Space>
      ),
    },
    {
      title: "授权 Bucket",
      dataIndex: "buckets",
      render: (buckets: AppKeyBucketPerm[]) => (
        <Space wrap size={[4, 4]}>
          {buckets.map((b) => (
            <Tag key={b.bucket}>
              {b.bucket} · {b.perms.map((p) => PERM_LABELS[p] || p).join("+")}
            </Tag>
          ))}
        </Space>
      ),
    },
    {
      title: "状态",
      dataIndex: "enabled",
      width: 90,
      render: (enabled: boolean) => (enabled ? <Tag color="green">启用</Tag> : <Tag>停用</Tag>),
    },
    {
      title: "过期时间",
      dataIndex: "expires_at",
      width: 160,
      render: (v?: string) => (v ? dayjs(v).format("YYYY-MM-DD HH:mm") : <Typography.Text type="secondary">永久</Typography.Text>),
    },
    {
      title: "创建时间",
      dataIndex: "created_at",
      width: 160,
      render: (v: string) => dayjs(v).format("YYYY-MM-DD HH:mm"),
    },
    {
      title: "操作",
      width: 140,
      render: (_, k) => (
        <Space>
          <Button type="link" size="small" icon={<EditOutlined />} onClick={() => openEdit(k)}>
            编辑
          </Button>
          <Popconfirm title="删除后该密钥立即失效，确定删除？" onConfirm={() => remove(k.id)}>
            <Button type="link" size="small" danger icon={<DeleteOutlined />}>
              删除
            </Button>
          </Popconfirm>
        </Space>
      ),
    },
  ];

  return (
    <Space direction="vertical" style={{ width: "100%" }} size={16}>
      <Card size="small" title={<Space><KeyOutlined />接入密钥（App Key）</Space>}>
        <Alert
          type="info"
          showIcon
          style={{ marginBottom: 16 }}
          message="接入密钥是给外部系统用的"
          description={
            <Space direction="vertical" size={4} style={{ width: "100%" }}>
              <span>
              其他系统要调用本网关的文件接口（上传 / 列表 / 下载 / 删除 / 直传凭证），使用
                <Typography.Text code>Authorization: Bearer {"<sk_xxx>"}</Typography.Text>
                请求头即可，权限被限制在这把密钥授权的 Bucket 和操作内，不会暴露后台管理能力。
              </span>
              <span>
                列表里的 <Typography.Text code>{"<ak_xxx>"}</Typography.Text> 只是密钥 ID，仅用于后台标识，不能调用文件接口；
                真正的明文密钥是 <Typography.Text code>{"<sk_xxx>"}</Typography.Text>，只在创建成功时显示一次，请立即复制保存。
              </span>
            </Space>
          }
        />
        <Space style={{ marginBottom: 16 }}>
          <Button type="primary" icon={<PlusOutlined />} onClick={openCreate}>
            新建密钥
          </Button>
          <Button icon={<ReloadOutlined />} onClick={load}>
            刷新
          </Button>
        </Space>
        <Table rowKey="id" size="middle" columns={columns} dataSource={keys} loading={loading} pagination={false} />
      </Card>

      {newSecret && (
        <Card size="small" title="密钥创建成功">
          <Alert
            type="success"
            showIcon
            message="明文密钥仅显示这一次"
            description={
              <Space direction="vertical" size={8} style={{ width: "100%" }}>
                <Typography.Text type="secondary">
                  这是 <Typography.Text code>sk_</Typography.Text> 开头的明文密钥，关闭后无法再查看，请立即复制保存。
                </Typography.Text>
                <Input.TextArea className="fs-key" rows={2} value={newSecret} readOnly />
                <Button
                  icon={<CopyOutlined />}
                  onClick={async () => {
                    await navigator.clipboard.writeText(newSecret);
                    message.success("已复制");
                  }}
                >
                  复制密钥
                </Button>
              </Space>
            }
          />
        </Card>
      )}

      <Modal
        title={editing ? "编辑密钥" : "新建密钥"}
        open={modalOpen}
        onOk={() => form.submit()}
        onCancel={() => setModalOpen(false)}
        confirmLoading={saving}
        width={640}
        destroyOnHidden
      >
        <Form form={form} layout="vertical" onFinish={submit}>
          <Form.Item name="name" label="名称" rules={[{ required: true, message: "请输入名称" }]}>
            <Input placeholder="例如：订单系统 / 客户端上传" />
          </Form.Item>
          <Form.Item name="enabled" label="启用" valuePropName="checked" initialValue>
            <Switch />
          </Form.Item>
          <Form.Item name="expires_at" label="过期时间（留空为永久有效）">
            <DatePicker showTime style={{ width: "100%" }} />
          </Form.Item>
          <Form.List name="buckets" rules={[{ validator: async (_, v) => {
            if (!v || v.length === 0) throw new Error("至少授权一个 Bucket");
          }}]}>
            {(fields, { add, remove }) => (
              <Space direction="vertical" style={{ width: "100%" }} size={8}>
                <Typography.Text type="secondary">授权 Bucket 与权限</Typography.Text>
                {fields.map((field) => (
                  <Space key={field.key} align="start" style={{ display: "flex" }} size={8}>
                    <Form.Item
                      {...field}
                      name={[field.name, "bucket"]}
                      rules={[{ required: true, message: "选择 Bucket" }]}
                      style={{ minWidth: 240, marginBottom: 0 }}
                    >
                      <Select
                        showSearch
                        placeholder="服务商/bucket"
                        optionFilterProp="label"
                        options={buckets.map((b) => ({ value: b.name, label: b.name }))}
                      />
                    </Form.Item>
                    <Form.Item
                      {...field}
                      name={[field.name, "perms"]}
                      rules={[{ required: true, message: "选择权限" }]}
                      style={{ minWidth: 260, marginBottom: 0 }}
                    >
                      <Select mode="multiple" placeholder="权限" options={[...PERM_OPTIONS]} />
                    </Form.Item>
                    <Button type="text" danger icon={<DeleteOutlined />} onClick={() => remove(field.name)} />
                  </Space>
                ))}
                <Button type="dashed" block icon={<PlusOutlined />} onClick={() => add({ bucket: undefined, perms: ["read"] })}>
                  添加 Bucket 授权
                </Button>
              </Space>
            )}
          </Form.List>
        </Form>
      </Modal>
    </Space>
  );
}
