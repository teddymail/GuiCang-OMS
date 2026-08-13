// 新建文件夹弹窗:输入名称后创建以 / 结尾的占位对象,成功后通知父页刷新。
import { useEffect, useState } from "react";
import { App, Input, Modal } from "antd";
import { createFolder } from "../api/client";

export interface NewFolderModalProps {
  open: boolean;
  provider: string;
  bucket: string;
  prefix: string;
  onClose: () => void;
  onDone: () => void;
}

export default function NewFolderModal({ open, provider, bucket, prefix, onClose, onDone }: NewFolderModalProps) {
  const { message } = App.useApp();
  const [name, setName] = useState("");
  const [busy, setBusy] = useState(false);

  useEffect(() => {
    if (open) setName("");
  }, [open]);

  const confirm = async () => {
    const folder = name.trim().replace(/\/+$/, "");
    if (!folder) {
      message.error("请输入文件夹名称");
      return;
    }
    setBusy(true);
    try {
      await createFolder(provider, bucket, prefix + folder + "/");
      message.success("文件夹已创建");
      onClose();
      onDone();
    } catch (e) {
      message.error(e instanceof Error ? e.message : "创建失败");
    } finally {
      setBusy(false);
    }
  };

  return (
    <Modal
      title="新建文件夹"
      open={open}
      onOk={confirm}
      onCancel={onClose}
      okText="创建"
      confirmLoading={busy}
      destroyOnClose
    >
      <Input
        placeholder="文件夹名称"
        value={name}
        onChange={(e) => setName(e.target.value)}
        onPressEnter={confirm}
        autoFocus
      />
    </Modal>
  );
}
