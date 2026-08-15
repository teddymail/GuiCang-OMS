// 复制 / 移动 / 重命名弹窗:自持目标 Bucket、文件夹与名称状态,
// 提交时调用 copy/move 接口,成功后通知父页刷新列表。
import { useEffect, useState } from "react";
import { App, Input, Modal, Select, Typography } from "antd";
import type { Bucket } from "../api/client";
import { copyObject, moveObject } from "../api/client";

export interface OpTarget {
  mode: "rename" | "copy" | "move";
  srcKey: string;
  srcName: string;
  isFolder: boolean;
}

export interface CopyMoveModalProps {
  opTarget: OpTarget | null;
  sourceBucket: string;
  buckets: Bucket[];
  defaultFolder: string;
  onClose: () => void;
  onDone: () => void;
}

export default function CopyMoveModal({ opTarget, sourceBucket, buckets, defaultFolder, onClose, onDone }: CopyMoveModalProps) {
  const { message } = App.useApp();
  const [dstBucket, setDstBucket] = useState("");
  const [dstFolder, setDstFolder] = useState("");
  const [dstName, setDstName] = useState("");
  const [busy, setBusy] = useState(false);

  // 每次打开时用当前目录预填目标。
  useEffect(() => {
    if (!opTarget) return;
    setDstBucket(sourceBucket);
    setDstFolder(defaultFolder);
    setDstName(opTarget.srcName);
  }, [opTarget, sourceBucket, defaultFolder]);

  const confirm = async () => {
    if (!opTarget) return;
    const name = dstName.trim();
    if (!name) {
      message.error("请输入目标名称");
      return;
    }
    const base = dstFolder.trim().replace(/\/+$/, "");
    const folderPart = base ? base + "/" : "";
    const suffix = opTarget.isFolder ? "/" : "";
    const src = { bucket: sourceBucket, key: opTarget.srcKey };
    const dst = {
      bucket: opTarget.mode === "rename" ? sourceBucket : dstBucket,
      key: folderPart + name + suffix,
    };
    setBusy(true);
    try {
      if (opTarget.mode === "copy") {
        await copyObject(src, dst);
        message.success("复制完成");
      } else {
        await moveObject(src, dst);
        message.success(opTarget.mode === "rename" ? "重命名完成" : "移动完成");
      }
      onClose();
      onDone();
    } catch (e) {
      message.error(e instanceof Error ? e.message : "操作失败");
    } finally {
      setBusy(false);
    }
  };

  return (
    <Modal
      title={
        opTarget
          ? opTarget.mode === "rename"
            ? `重命名 ${opTarget.srcName}`
            : opTarget.mode === "copy"
              ? `复制 ${opTarget.srcName} 到`
              : `移动 ${opTarget.srcName} 到`
          : ""
      }
      open={!!opTarget}
      onOk={confirm}
      onCancel={onClose}
      okText={opTarget?.mode === "rename" ? "重命名" : opTarget?.mode === "copy" ? "复制" : "移动"}
      confirmLoading={busy}
      destroyOnClose
    >
      {opTarget && opTarget.mode !== "rename" && (
        <>
          <div style={{ marginBottom: 8 }}>
            <Typography.Text type="secondary">目标 Bucket（服务商自动解析）</Typography.Text>
          </div>
          <Select
            style={{ width: "100%", marginBottom: 12 }}
            showSearch
            value={dstBucket}
            onChange={setDstBucket}
            optionFilterProp="label"
            options={buckets.map((b) => ({ value: b.name, label: b.name }))}
          />
        </>
      )}
      <div style={{ marginBottom: 8 }}>
        <Typography.Text type="secondary">目标文件夹（留空为根目录）</Typography.Text>
      </div>
      <Input
        placeholder="例如 dir/sub/"
        value={dstFolder}
        onChange={(e) => setDstFolder(e.target.value)}
        style={{ marginBottom: 12 }}
        disabled={opTarget?.mode === "rename"}
      />
      <div style={{ marginBottom: 8 }}>
        <Typography.Text type="secondary">名称</Typography.Text>
      </div>
      <Input
        placeholder={opTarget?.isFolder ? "文件夹名称" : "文件名称"}
        value={dstName}
        onChange={(e) => setDstName(e.target.value)}
        onPressEnter={confirm}
        autoFocus
      />
    </Modal>
  );
}
