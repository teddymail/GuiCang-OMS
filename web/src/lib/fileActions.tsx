// 文件行操作菜单:属性 / 预览 / 下载 / 复制链接 / 重命名 / 复制 / 移动 / 删除。
// 表格操作列的下拉与右键菜单共用同一份构建逻辑。
import type { MenuProps } from "antd";
import {
  CopyOutlined, DeleteOutlined, DownloadOutlined, EditOutlined, EyeOutlined,
  InfoCircleOutlined, LinkOutlined, SwapOutlined,
} from "@ant-design/icons";
import type { ObjectInfo } from "../api/client";
import { previewKind } from "./fileMeta";

export interface RowActions {
  onProps: (row: ObjectInfo) => void;
  onPreview: (row: ObjectInfo) => void;
  onDownload: (row: ObjectInfo) => void;
  onLink: (row: ObjectInfo) => void;
  onRename: (row: ObjectInfo) => void;
  onCopy: (row: ObjectInfo) => void;
  onMove: (row: ObjectInfo) => void;
  onDelete: (row: ObjectInfo) => void;
}

export function buildRowMenu(row: ObjectInfo, a: RowActions): MenuProps {
  const isFolder = row.key.endsWith("/");
  const kind = previewKind(row.key);
  const items: MenuProps["items"] = [
    { key: "prop", label: "属性", icon: <InfoCircleOutlined />, onClick: () => a.onProps(row) },
  ];
  if (kind) {
    items.push({ key: "preview", label: "预览", icon: <EyeOutlined />, onClick: () => a.onPreview(row) });
  }
  if (!isFolder) {
    items.push(
      { key: "download", label: "下载", icon: <DownloadOutlined />, onClick: () => a.onDownload(row) },
      { key: "link", label: "复制签名链接", icon: <LinkOutlined />, onClick: () => a.onLink(row) }
    );
  }
  items.push({ type: "divider" });
  items.push(
    { key: "rename", label: "重命名", icon: <EditOutlined />, onClick: () => a.onRename(row) },
    { key: "copy", label: "复制", icon: <CopyOutlined />, onClick: () => a.onCopy(row) },
    { key: "move", label: "移动", icon: <SwapOutlined />, onClick: () => a.onMove(row) },
    { type: "divider" },
    { key: "delete", label: "删除", icon: <DeleteOutlined />, danger: true, onClick: () => a.onDelete(row) }
  );
  return { items };
}
