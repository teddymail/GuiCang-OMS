// 接入密钥管理页：为外部系统签发受控的访问密钥（sk_xxx）。
// 每把密钥绑定若干全局唯一 bucket 与权限（读 / 写 / 删 / 管理），
// 外部系统用 Authorization: Bearer <sk_xxx> 调用文件接口，
// 不再需要把完整的 Admin Token 交给第三方。
import { useEffect, useState } from "react";
import {
  Alert, App, Button, Card, DatePicker, Form, Input, Modal, Popconfirm, Select, Space, Switch, Table, Tag, Tooltip, Typography,
} from "antd";
import type { ColumnsType } from "antd/es/table";
import { CopyOutlined, DeleteOutlined, EditOutlined, EyeOutlined, KeyOutlined, PlusOutlined, ReloadOutlined } from "@ant-design/icons";
import dayjs, { Dayjs } from "dayjs";
import {
  AppKey, AppKeyBucketPerm, AppKeyInput, PERM_OPTIONS, Bucket,
  createAppKey, deleteAppKey, getAppKeySecret, listAppKeys, listBuckets, updateAppKey,
} from "../api/client";
import { copyText } from "../lib/clipboard";

const PERM_LABELS: Record<string, string> = Object.fromEntries(
  PERM_OPTIONS.map((o) => [o.value, o.value])
);

interface KeyFormValues {
  name: string;
  enabled: boolean;
  buckets: AppKeyBucketPerm[];
  expires_at?: Dayjs;
}

interface RevealedSecret {
  id: string;
  name: string;
  secret: string;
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
  const [copying, setCopying] = useState(false);
  const [revealedSecret, setRevealedSecret] = useState<RevealedSecret | null>(null);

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
    form.resetFields();
    form.setFieldsValue({
      enabled: true,
      buckets: [{ bucket: undefined as unknown as string, perms: ["read"] }],
    });
    setModalOpen(true);
  };

  const openEdit = (k: AppKey) => {
    setEditing(k);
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
        setRevealedSecret({ id: res.key.id, name: res.key.name, secret: res.secret });
        message.success("密钥已创建并立即生效");
      }
      setModalOpen(false);
      load();
    } catch (e) {
      message.error((e as Error).message);
    } finally {
      setSaving(false);
    }
  };

  const reveal = async (k: AppKey) => {
    if (!k.secret_available) {
      message.warning("旧密钥只保存了不可逆哈希，无法恢复明文；请新建密钥替换");
      return;
    }
    try {
      const secret = await getAppKeySecret(k.id);
      setRevealedSecret({ id: k.id, name: k.name, secret });
    } catch (e) {
      message.error((e as Error).message);
    }
  };

  const copyRevealedSecret = async () => {
    if (!revealedSecret) return;
    setCopying(true);
    try {
      await copyText(revealedSecret.secret);
      message.success("密钥已复制");
    } catch (e) {
      message.error(e instanceof Error ? e.message : "复制失败，请手动选择密钥后复制");
    } finally {
      setCopying(false);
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
          <Space size={6}>
            <Typography.Text strong>{name}</Typography.Text>
            <Tag color={k.secret_available ? "blue" : "orange"}>
              {k.secret_available ? "可查看" : "旧密钥"}
            </Tag>
          </Space>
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
      width: 230,
      render: (_, k) => (
        <Space>
          <Tooltip title={k.secret_available ? "查看明文密钥" : "旧密钥只保存哈希，无法恢复；请新建密钥替换"}>
            <Button
              type="link"
              size="small"
              icon={<EyeOutlined />}
              disabled={!k.secret_available}
              onClick={() => reveal(k)}
            >
              查看
            </Button>
          </Tooltip>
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
                真正的明文密钥是 <Typography.Text code>{"<sk_xxx>"}</Typography.Text>，登录后台的管理员可随时查看。
                升级前创建的旧密钥只保存了不可逆哈希，无法恢复明文，需要新建密钥替换。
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
                        placeholder="选择已配置的 Bucket"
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

      <Modal
        title={`密钥内容${revealedSecret ? ` · ${revealedSecret.name}` : ""}`}
        open={revealedSecret !== null}
        onCancel={() => setRevealedSecret(null)}
        destroyOnHidden
        footer={[
          <Button key="close" onClick={() => setRevealedSecret(null)}>关闭</Button>,
          <Button key="copy" type="primary" icon={<CopyOutlined />} loading={copying} onClick={copyRevealedSecret}>
            复制密钥
          </Button>,
        ]}
      >
        <Space direction="vertical" size={10} style={{ width: "100%" }}>
          <Alert
            type="warning"
            showIcon
            message="这是可直接调用文件接口的凭证"
            description="请只在可信系统中使用，并通过 Authorization: Bearer 请求头传递，不要写入前端代码或公开日志。"
          />
          <Input.TextArea className="fs-key" rows={3} value={revealedSecret?.secret || ""} readOnly />
          {revealedSecret && (
            <Typography.Text code type="secondary" style={{ fontSize: 12 }}>
              {revealedSecret.id}
            </Typography.Text>
          )}
        </Space>
      </Modal>
    </Space>
  );
}
