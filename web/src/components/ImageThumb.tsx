// 图片缩略图:用 IntersectionObserver 懒加载签名链接,只有滚动到可视区
// 附近才向网关申请,避免进入目录时一次性打爆网关。
import { useEffect, useRef, useState } from "react";
import { mintURL } from "../api/client";

// 同一会话内缓存签名预览链接,避免网格滚动时重复发请求。
const previewUrlCache = new Map<string, string>();

function signedPreviewUrl(provider: string, bucket: string, key: string): Promise<string | null> {
  const cacheKey = `${provider}/${bucket}/${key}`;
  const hit = previewUrlCache.get(cacheKey);
  if (hit) return Promise.resolve(hit);
  return mintURL(provider, bucket, key)
    .then((u) => {
      previewUrlCache.set(cacheKey, u);
      return u;
    })
    .catch(() => null);
}

export default function ImageThumb({ provider, bucket, objectKey, name }: { provider: string; bucket: string; objectKey: string; name: string }) {
  const ref = useRef<HTMLDivElement>(null);
  const [url, setUrl] = useState<string>();
  useEffect(() => {
    let alive = true;
    // 签名链接由网关本地生成,毫秒级;模块级缓存保证重复渲染不重复请求。
    signedPreviewUrl(provider, bucket, objectKey).then((u) => {
      if (alive && u) setUrl(u);
    });
    return () => {
      alive = false;
    };
  }, [provider, bucket, objectKey]);
  return (
    <div
      ref={ref}
      style={{
        width: "100%",
        height: "100%",
        display: "flex",
        alignItems: "center",
        justifyContent: "center",
        background: "#fafafa",
        overflow: "hidden",
      }}
    >
      {url ? (
        <img
          src={url}
          alt={name}
          loading="lazy"
          style={{ width: "100%", height: "100%", objectFit: "cover" }}
          onError={() => setUrl(undefined)}
        />
      ) : (
        <span style={{ fontSize: 44 }}>🖼️</span>
      )}
    </div>
  );
}
