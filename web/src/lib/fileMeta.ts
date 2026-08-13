// 文件类型识别与可视化元数据:扩展名分组、emoji 图标、存储类型文案。
// 纯函数模块,不依赖 React,供文件管理页与各弹窗组件复用。
import type { StorageType } from "../api/client";

const IMAGE_EXT = ["jpg", "jpeg", "png", "gif", "webp", "bmp", "svg", "ico", "avif"];
const VIDEO_EXT = ["mp4", "mkv", "avi", "mov", "webm", "flv", "m4v", "ts"];
const AUDIO_EXT = ["mp3", "wav", "flac", "aac", "ogg", "m4a"];

// 文件卡片可视化:彩色 emoji + 渐变底色 + 扩展名角标,比线条图标更直观。
const FILE_GLYPH: Record<string, { glyph: string; bg: string }> = {
  image: { glyph: "🖼️", bg: "linear-gradient(135deg,#e6f4ff,#d6e4ff)" },
  video: { glyph: "🎬", bg: "linear-gradient(135deg,#f9f0ff,#efdbff)" },
  audio: { glyph: "🎵", bg: "linear-gradient(135deg,#e6fffb,#b5f5ec)" },
  pdf: { glyph: "📕", bg: "linear-gradient(135deg,#fff1f0,#ffccc7)" },
  word: { glyph: "📘", bg: "linear-gradient(135deg,#e6f4ff,#bae0ff)" },
  excel: { glyph: "📗", bg: "linear-gradient(135deg,#f6ffed,#b7eb8f)" },
  ppt: { glyph: "📙", bg: "linear-gradient(135deg,#fff7e6,#ffd591)" },
  zip: { glyph: "🗜️", bg: "linear-gradient(135deg,#fafafa,#d9d9d9)" },
  code: { glyph: "💻", bg: "linear-gradient(135deg,#f9f0ff,#d3adf7)" },
  text: { glyph: "📄", bg: "linear-gradient(135deg,#fafafa,#e8e8e8)" },
  db: { glyph: "🗄️", bg: "linear-gradient(135deg,#fff7e6,#ffe7ba)" },
  pkg: { glyph: "📦", bg: "linear-gradient(135deg,#e6f4ff,#bae0ff)" },
  default: { glyph: "📄", bg: "linear-gradient(135deg,#fafafa,#e8e8e8)" },
};

export const STORAGE_HINTS: Record<StorageType, string> = {
  standard: "高吞吐低延迟,适合频繁访问的活跃数据",
  infrequent: "月成本更低,适合低频访问的长期数据",
  archive: "归档级冷数据,读取前需解冻",
  deep_archive: "成本最低,几乎不访问的数据,读取前需解冻",
};

export const STORAGE_LABELS: Record<string, string> = {
  standard: "标准存储",
  infrequent: "低频存储",
  archive: "归档存储",
  deep_archive: "深度归档存储",
};

export const STORAGE_COLORS: Record<string, string> = {
  standard: "blue",
  infrequent: "geekblue",
  archive: "orange",
  deep_archive: "red",
};

export function fileExt(key: string): string {
  if (key.endsWith("/")) return "";
  const parts = key.split(".");
  return parts.length > 1 ? parts.pop()!.toLowerCase() : "";
}

export function fmtSize(n?: number): string {
  if (n == null) return "-";
  const units = ["B", "KB", "MB", "GB", "TB"];
  let i = 0;
  let v = n;
  while (v >= 1024 && i < units.length - 1) {
    v /= 1024;
    i++;
  }
  return v.toFixed(i === 0 ? 0 : 1) + " " + units[i];
}

// fileVisual 返回文件的 emoji 图标与渐变底色,按扩展名分组。
export function fileVisual(key: string): { glyph: string; bg: string } {
  const ext = fileExt(key);
  if (IMAGE_EXT.includes(ext)) return FILE_GLYPH.image;
  if (VIDEO_EXT.includes(ext)) return FILE_GLYPH.video;
  if (AUDIO_EXT.includes(ext)) return FILE_GLYPH.audio;
  if (ext === "pdf") return FILE_GLYPH.pdf;
  if (["doc", "docx", "odt"].includes(ext)) return FILE_GLYPH.word;
  if (["xls", "xlsx", "csv", "ods"].includes(ext)) return FILE_GLYPH.excel;
  if (["ppt", "pptx", "odp"].includes(ext)) return FILE_GLYPH.ppt;
  if (["zip", "rar", "7z", "tar", "gz", "bz2", "xz"].includes(ext)) return FILE_GLYPH.zip;
  if (["json", "sql", "db", "sqlite", "mdb"].includes(ext)) return FILE_GLYPH.db;
  if (["exe", "apk", "dmg", "ipa", "deb", "rpm", "msi"].includes(ext)) return FILE_GLYPH.pkg;
  if (["txt", "md", "log", "yaml", "yml", "xml", "html", "css", "js", "ts", "go", "py", "java", "c", "cpp", "sh", "php", "rb", "rs", "vue", "jsx", "tsx"].includes(ext)) {
    return FILE_GLYPH.code;
  }
  return FILE_GLYPH.default;
}

// previewKind 判断文件能否在浏览器内预览(image/video/audio)。
export function previewKind(key: string): "image" | "video" | "audio" | null {
  const ext = fileExt(key);
  if (IMAGE_EXT.includes(ext)) return "image";
  if (VIDEO_EXT.includes(ext)) return "video";
  if (AUDIO_EXT.includes(ext)) return "audio";
  return null;
}
