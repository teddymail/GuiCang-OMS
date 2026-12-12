// 文件属性弹窗:展示对象元信息(大小/类型/存储类/ETag/自定义元数据等)。
import { App, Button, Descriptions, Modal, Space, Tag, Typography } from "antd";
import { CopyOutlined } from "@ant-design/icons";
import dayjs from "dayjs";
import type { ObjectInfo } from "../api/client";
import { copyText } from "../lib/clipboard";
import { STORAGE_COLORS, STORAGE_LABELS, fileVisual, fmtSize } from "../lib/fileMeta";

export interface StatState {
  object: ObjectInfo;
  link: string | null;
  name: string;
  isFolder: boolean;
}

export default function FilePropertiesModal({ stat, onClose }: { stat: StatState | null; onClose: () => void }) {
  const { message } = App.useApp();
  if (!stat) return null;
  const { object: o, link, name, isFolder } = stat;
  const vis = fileVisual(stat.object.key);
  const copyLink = async () => {
    if (!link) return;
    try {
      await copyText(link);
      message.success("链接已复制");
    } catch (e) {
      message.error(e instanceof Error ? e.message : "复制失败，请手动选择链接后复制");
    }
  };
  return (
    <Modal
      title="文件属性"
      open
      width={560}
      okText="关闭"
      onOk={onClose}
      onCancel={onClose}
      cancelButtonProps={{ style: { display: "none" } }}
    >
      <div style={{ display: "flex", alignItems: "center", gap: 12, marginBottom: 16 }}>
        <div
          style={{
            width: 56,
            height: 56,
            borderRadius: 10,
            display: "flex",
            alignItems: "center",
            justifyContent: "center",
            fontSize: 30,
            background: isFolder ? "linear-gradient(135deg,#fffbe6,#ffe58f)" : vis.bg,
            flexShrink: 0,
          }}
        >
          {isFolder ? "📁" : vis.glyph}
        </div>
        <div style={{ minWidth: 0 }}>
          <div style={{ fontSize: 15, fontWeight: 600, wordBreak: "break-all" }}>{name}</div>
          <div style={{ color: "rgba(0,0,0,.45)", fontSize: 12, wordBreak: "break-all", marginTop: 2 }}>
            {stat.object.key}
          </div>
        </div>
      </div>
      <Descriptions bordered size="small" column={1} labelStyle={{ width: 110 }}>
        <Descriptions.Item label="大小">
          {fmtSize(o.size)}
          {o.size != null ? ` (${o.size.toLocaleString()} 字节)` : ""}
        </Descriptions.Item>
        <Descriptions.Item label="类型">{o.mime_type || "-"}</Descriptions.Item>
        {!isFolder && o.storage_class && (
          <Descriptions.Item label="存储类型">
            <Tag color={STORAGE_COLORS[o.storage_class]}>{STORAGE_LABELS[o.storage_class] || o.storage_class}</Tag>
          </Descriptions.Item>
        )}
        {o.region && <Descriptions.Item label="存储区域">{o.region}</Descriptions.Item>}
        <Descriptions.Item label="上传时间">
          {o.last_modified ? dayjs(o.last_modified).format("YYYY-MM-DD HH:mm:ss") : "-"}
        </Descriptions.Item>
        {o.etag && (
          <Descriptions.Item label="Hash / ETag">
            <Typography.Text copyable style={{ wordBreak: "break-all" }}>{o.etag}</Typography.Text>
          </Descriptions.Item>
        )}
        {o.md5 && (
          <Descriptions.Item label="MD5">
            <Typography.Text copyable style={{ wordBreak: "break-all" }}>{o.md5}</Typography.Text>
          </Descriptions.Item>
        )}
        {o.status != null && o.status > 0 && (
          <Descriptions.Item label="状态">{o.status === 1 ? "已禁用" : "启用"}</Descriptions.Item>
        )}
        {o.restore_status != null && o.restore_status > 0 && (
          <Descriptions.Item label="解冻状态">
            {o.restore_status === 1 ? "解冻中" : o.restore_status === 2 ? "解冻完成" : "-"}
          </Descriptions.Item>
        )}
        {o.end_user && <Descriptions.Item label="EndUser">{o.end_user}</Descriptions.Item>}
        {o.expiration != null && o.expiration > 0 && (
          <Descriptions.Item label="过期时间">{dayjs(o.expiration * 1000).format("YYYY-MM-DD HH:mm:ss")}</Descriptions.Item>
        )}
        {o.metadata && Object.keys(o.metadata).length > 0 && (
          <Descriptions.Item label="自定义元数据">
            {Object.entries(o.metadata).map(([k, v]) => (
              <div key={k} style={{ wordBreak: "break-all" }}>{k}: {v}</div>
            ))}
          </Descriptions.Item>
        )}
        {link && (
          <Descriptions.Item label="访问链接">
            <Space style={{ width: "100%" }}>
              <Typography.Text ellipsis style={{ maxWidth: 300 }}>{link}</Typography.Text>
              <Button
                size="small"
                icon={<CopyOutlined />}
                onClick={copyLink}
              />
            </Space>
          </Descriptions.Item>
        )}
      </Descriptions>
    </Modal>
  );
}
