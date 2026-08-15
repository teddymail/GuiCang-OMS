// 分片上传客户端：会话式 + 断点续传。
import { StorageType, api, CHUNK_SIZE, getAppKey, UploadSession, ObjectInfo } from "./client";

const SESSION_KEY = "fs_upload_sessions";

function loadSessions(): Record<string, string> {
  try {
    return JSON.parse(localStorage.getItem(SESSION_KEY) || "{}");
  } catch {
    return {};
  }
}

function saveSessions(s: Record<string, string>) {
  localStorage.setItem(SESSION_KEY, JSON.stringify(s));
}

export interface UploadTask {
  bucket: string; // 全局唯一 bucket 名
  key: string;
  file: File;
  session?: UploadSession;
  progress: number; // 0-100
  status: "pending" | "uploading" | "done" | "error";
  error?: string;
  storageType?: StorageType;
}

// 上传单个文件（分片 + 自动续传）。task 对象会被原地更新用于进度展示。
export async function uploadFile(task: UploadTask, onProgress: (pct: number) => void): Promise<ObjectInfo> {
  const { bucket, key, file } = task;
  const totalChunks = Math.max(1, Math.ceil(file.size / CHUNK_SIZE));
  const sessions = loadSessions();
  const savedId = sessions[`${bucket}|${key}`];

  let sess: UploadSession = await api<UploadSession>("/upload/sessions", {
    method: "POST",
    body: {
      bucket,
      key,
      total_size: file.size,
      chunk_size: CHUNK_SIZE,
      mime_type: file.type || "application/octet-stream",
      storage_type: task.storageType || "standard",
      session_id: savedId,
    },
  });
  sessions[`${bucket}|${key}`] = sess.id;
  saveSessions(sessions);
  task.session = sess;

  const uploaded = new Set(sess.uploaded.map((p) => p.index));
  const progressOf = (i: number) => Math.round(((i + 1) / totalChunks) * 100);
  for (let i = 0; i < totalChunks; i++) {
    // 定期向网关确认进度，支持服务端重启后的续传。
    if (i > 0 && i % 4 === 0) {
      sess = await api<UploadSession>(`/upload/sessions/${sess.id}`);
      for (const p of sess.uploaded) uploaded.add(p.index);
    }
    if (uploaded.has(i)) {
      onProgress(progressOf(i));
      continue;
    }
    const blob = file.slice(i * CHUNK_SIZE, Math.min((i + 1) * CHUNK_SIZE, file.size));
    const res = await fetch(`/api/v1/upload/sessions/${sess.id}/chunks/${i}`, {
      method: "PUT",
      headers: { Authorization: "Bearer " + getAppKey(), "Content-Type": "application/octet-stream" },
      body: blob,
    });
    if (!res.ok) {
      throw new Error(`分片 ${i + 1}/${totalChunks} 上传失败 (HTTP ${res.status})`);
    }
    onProgress(progressOf(i));
  }

  const done = await api<{ object: ObjectInfo }>(`/upload/sessions/${sess.id}/complete`, { method: "POST" });
  delete sessions[`${bucket}|${key}`];
  saveSessions(sessions);
  return done.object;
}
