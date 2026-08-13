// 上传弹窗:自持任务队列(UploadQueue)、存储类型与拖拽选择。
// 任务列表在弹窗内部管理,完成/移除通过回调通知父页刷新。
import { useRef, useState } from "react";
import { Button, Modal, Radio, Space, Typography, Upload } from "antd";
import { CloudUploadOutlined } from "@ant-design/icons";
import { STORAGE_OPTIONS, StorageType } from "../api/client";
import type { UploadTask } from "../api/upload";
import { STORAGE_HINTS } from "../lib/fileMeta";
import UploadQueue, { UploadQueueHandle } from "./UploadQueue";

export interface UploadModalProps {
  open: boolean;
  provider: string;
  bucket: string;
  prefix: string;
  onClose: () => void;
  onUploaded: () => void;
}

export default function UploadModal({ open, provider, bucket, prefix, onClose, onUploaded }: UploadModalProps) {
  const [tasks, setTasks] = useState<UploadTask[]>([]);
  const [storageType, setStorageType] = useState<StorageType>("standard");
  const [uploading, setUploading] = useState(false);
  const uploadRef = useRef<UploadQueueHandle>(null);

  const addFiles = (fileList: File[]) => {
    const next = fileList.map((f) => ({
      bucket: `${provider}/${bucket}`,
      key: prefix ? prefix.replace(/\/$/, "") + "/" + f.name : f.name,
      file: f,
      progress: 0,
      status: "pending" as const,
      storageType,
    }));
    setTasks((prev) => [...prev, ...next]);
    return false;
  };

  const removeTask = (task: UploadTask) => {
    setTasks((prev) => prev.filter((t) => t !== task));
  };

  const close = () => {
    if (uploading) return;
    setTasks([]);
    onClose();
  };

  return (
    <Modal
      title="上传文件"
      open={open}
      onCancel={close}
      width={640}
      destroyOnClose
      footer={
        <div style={{ display: "flex", justifyContent: "space-between", alignItems: "center" }}>
          <Typography.Text type="secondary">
            {tasks.filter((t) => t.status === "pending" || t.status === "error").length} 个文件待上传
          </Typography.Text>
          <Space>
            <Button onClick={close} disabled={uploading}>取消</Button>
            <Button
              type="primary"
              loading={uploading}
              disabled={tasks.length === 0}
              onClick={() => uploadRef.current?.start()}
            >
              {uploading ? "上传中…" : "开始上传"}
            </Button>
          </Space>
        </div>
      }
    >
      <div style={{ marginBottom: 12 }}>
        <Typography.Text type="secondary">存储空间</Typography.Text>
        <div style={{ marginTop: 4, marginBottom: prefix ? 2 : 0 }}>
          <Typography.Text code>{provider}/{bucket}</Typography.Text>
        </div>
        {prefix && (
          <Typography.Text type="secondary" style={{ fontSize: 12 }}>
            上传至目录: {prefix}
          </Typography.Text>
        )}
      </div>
      <div style={{ marginBottom: 8 }}>
        <Typography.Text type="secondary">存储类型</Typography.Text>
      </div>
      <Radio.Group
        value={storageType}
        onChange={(e) => setStorageType(e.target.value)}
        style={{ marginBottom: 8, display: "flex", flexWrap: "wrap", gap: 4 }}
      >
        {STORAGE_OPTIONS.map((o) => (
          <Radio.Button key={o.value} value={o.value}>{o.label}</Radio.Button>
        ))}
      </Radio.Group>
      <Typography.Text type="secondary" style={{ fontSize: 12, display: "block", marginBottom: 12 }}>
        {STORAGE_HINTS[storageType]}
      </Typography.Text>
      <Upload.Dragger
        multiple
        showUploadList={false}
        beforeUpload={(f) => {
          addFiles([f]);
          return false;
        }}
        style={{ marginBottom: 16 }}
      >
        <p className="ant-upload-drag-icon">
          <CloudUploadOutlined />
        </p>
        <p className="ant-upload-text">点击选择文件,或将文件拖拽到这里</p>
        <p className="ant-upload-hint">8 MiB 分片 + 断点续传,支持大文件;断网后重新选择同一文件自动续传</p>
      </Upload.Dragger>
      <UploadQueue
        ref={uploadRef}
        tasks={tasks}
        onFinished={onUploaded}
        onRemove={removeTask}
        onRunningChange={setUploading}
      />
    </Modal>
  );
}
