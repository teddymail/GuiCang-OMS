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
  // 批量复制/移动:传 srcKeys 后忽略 srcKey/srcName,名称保持不变。
  srcKeys?: string[];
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
  const isBatch = !!opTarget?.srcKeys?.length;

  // 每次打开时用当前目录预填目标。
  useEffect(() => {
    if (!opTarget) return;
    setDstBucket(sourceBucket);
    setDstFolder(defaultFolder);
    setDstName(isBatch ? "" : opTarget.srcName);
  }, [opTarget, sourceBucket, defaultFolder]);

  const confirm = async () => {
    if (!opTarget) return;
    const base = dstFolder.trim().replace(/\/+$/, "");
    const folderPart = base ? base + "/" : "";
    const srcs = isBatch ? opTarget.srcKeys || [] : [opTarget.srcKey];
    const dsts = srcs.map((srcKey) => {
      if (isBatch) {
        // 批量:目标名称保持原名(含文件夹后缀)。
        const suffix = srcKey.endsWith("/") ? "/" : "";
        const name = srcKey.replace(/\/+$/, "").split("/").pop() || srcKey;
        return { bucket: dstBucket, key: folderPart + name + suffix };
      }
      const name = dstName.trim();
      const suffix = opTarget.isFolder ? "/" : "";
      return { bucket: opTarget.mode === "rename" ? sourceBucket : dstBucket, key: folderPart + name + suffix };
    });
    if (!isBatch && !dstName.trim()) {
      message.error("请输入目标名称");
      return;
    }
    setBusy(true);
    try {
      let ok = 0;
      let failed = 0;
      for (let i = 0; i < srcs.length; i++) {
        const src = { bucket: sourceBucket, key: srcs[i] };
        try {
          if (opTarget.mode === "copy") {
            await copyObject(src, dsts[i]);
          } else {
            await moveObject(src, dsts[i]);
          }
          ok++;
        } catch {
          failed++;
        }
      }
      if (failed) {
        message.warning(`完成：成功 ${ok} 项，失败 ${failed} 项`);
      } else if (isBatch) {
        message.success(opTarget.mode === "copy" ? `已复制 ${ok} 项` : `已移动 ${ok} 项`);
      } else {
        message.success(opTarget.mode === "copy" ? "复制完成" : opTarget.mode === "rename" ? "重命名完成" : "移动完成");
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
          ? isBatch
            ? `${opTarget.mode === "copy" ? "复制" : "移动"} ${opTarget.srcKeys?.length || 0} 项到`
            : opTarget.mode === "rename"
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
      {!isBatch && (
        <>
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
        </>
      )}
    </Modal>
  );
}
