// 媒体预览弹窗:图片 / 视频 / 音频共用,按类型调整宽度。
import { Modal } from "antd";

export interface PreviewState {
  kind: "image" | "video" | "audio";
  url: string;
  name: string;
}

export default function PreviewModal({ preview, onClose }: { preview: PreviewState | null; onClose: () => void }) {
  return (
    <Modal
      title={preview?.name}
      open={!!preview}
      footer={null}
      width={preview?.kind === "video" ? 880 : 720}
      onCancel={onClose}
      destroyOnClose
    >
      {preview?.kind === "image" && (
        <div style={{ textAlign: "center" }}>
          <img src={preview.url} alt={preview.name} style={{ maxWidth: "100%", maxHeight: "70vh" }} />
        </div>
      )}
      {preview?.kind === "video" && (
        <video src={preview.url} controls autoPlay style={{ width: "100%", maxHeight: "70vh" }} />
      )}
      {preview?.kind === "audio" && (
        <div style={{ padding: "40px 0", textAlign: "center" }}>
          <audio src={preview.url} controls autoPlay style={{ width: "100%" }} />
        </div>
      )}
    </Modal>
  );
}
