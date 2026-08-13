import { forwardRef, useEffect, useImperativeHandle, useRef, useState } from "react";
import { Button, List, Progress, Space, Tag, Typography } from "antd";
import { CloseOutlined, ReloadOutlined } from "@ant-design/icons";
import { ObjectInfo, STORAGE_OPTIONS } from "../api/client";
import { UploadTask, uploadFile } from "../api/upload";

export interface UploadQueueHandle {
  start: () => Promise<void>;
}

interface Props {
  tasks: UploadTask[];
  onFinished: (task: UploadTask, info: ObjectInfo) => void;
  onRemove?: (task: UploadTask) => void;
  onRunningChange?: (running: boolean) => void;
}

// 上传任务队列:最多 2 个并发,逐个推进。断网后重新选择同一文件
// 会自动续传(会话按 bucket|key 保存在 localStorage)。
const UploadQueue = forwardRef<UploadQueueHandle, Props>(function UploadQueue({ tasks, onFinished, onRemove, onRunningChange }, ref) {
  const [running, setRunning] = useState(false);
  const queue = useRef<UploadTask[]>([]);

  useEffect(() => {
    queue.current = tasks;
  }, [tasks]);

  const setRunningBoth = (v: boolean) => {
    setRunning(v);
    onRunningChange?.(v);
  };

  const runAll = async () => {
    if (running) return;
    setRunningBoth(true);
    try {
      const pending = () => queue.current.filter((t) => t.status === "pending" || t.status === "error");
      while (true) {
        const batch = pending().slice(0, 2);
        if (batch.length === 0) break;
        await Promise.all(
          batch.map(async (task) => {
            task.status = "uploading";
            try {
              const info = await uploadFile(task, (pct) => {
                task.progress = pct;
                forceRender();
              });
              task.status = "done";
              task.progress = 100;
              onFinished(task, info);
            } catch (e) {
              task.status = "error";
              task.error = e instanceof Error ? e.message : "上传失败";
            }
          })
        );
      }
    } finally {
      setRunningBoth(false);
      forceRender();
    }
  };

  useImperativeHandle(ref, () => ({ start: runAll }));

  const [, setTick] = useState(0);
  const forceRender = () => setTick((t) => t + 1);

  const statusColor: Record<UploadTask["status"], string> = {
    pending: "default",
    uploading: "processing",
    done: "success",
    error: "error",
  };
  const statusText: Record<UploadTask["status"], string> = {
    pending: "待上传",
    uploading: "上传中",
    done: "已完成",
    error: "失败",
  };
  const storageLabel = (v?: string) => STORAGE_OPTIONS.find((o) => o.value === v)?.label;

  return (
    <List
      size="small"
      dataSource={tasks}
      locale={{ emptyText: "尚未选择文件,点击上方区域选择" }}
      renderItem={(task) => (
        <List.Item
          actions={[
            (task.status === "error" || task.status === "pending") && (
              <Button
                key="retry"
                size="small"
                icon={<ReloadOutlined />}
                disabled={running}
                onClick={() => {
                  task.status = "pending";
                  task.error = undefined;
                  forceRender();
                }}
              >
                重试
              </Button>
            ),
            !running && task.status !== "done" && (
              <Button
                key="remove"
                size="small"
                type="text"
                icon={<CloseOutlined />}
                title="移除"
                onClick={() => onRemove?.(task)}
              />
            ),
          ]}
        >
          <Space direction="vertical" style={{ width: "100%" }}>
            <Space wrap>
              <Typography.Text className="fs-key">{task.key}</Typography.Text>
              {task.storageType && task.storageType !== "standard" && (
                <Tag color="geekblue">{storageLabel(task.storageType)}</Tag>
              )}
              <Tag color={statusColor[task.status]}>
                {task.status === "uploading" ? `上传中 ${task.progress}%` : statusText[task.status]}
              </Tag>
              {task.status === "error" && <Typography.Text type="danger">{task.error}</Typography.Text>}
            </Space>
            {(task.status === "uploading" || task.status === "done") && <Progress percent={task.progress} size="small" />}
          </Space>
        </List.Item>
      )}
    />
  );
});

export default UploadQueue;
