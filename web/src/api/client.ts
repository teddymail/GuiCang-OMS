// 与网关 REST API 对齐的类型化客户端。
// 两套凭证分开管理:
// - 接入密钥 app_key(sk_xxx):文件接口(上传/下载/管理)只认它;
// - 登录会话 token:仅用于 /api/v1/buckets、/admin/* 等后台管理接口。
const TOKEN_KEY = "fs_admin_token";
const APP_KEY_KEY = "fs_admin_app_key";
const USERNAME_KEY = "fs_admin_username";
export const CHUNK_SIZE = 8 * 1024 * 1024;

// 存储类型:各云厂商在上传时映射到自己的存储等级(七牛 fileType /
// OSS x-oss-storage-class / COS x-cos-storage-class)。
export const STORAGE_OPTIONS = [
  { value: "standard", label: "标准存储" },
  { value: "infrequent", label: "低频存储" },
  { value: "archive", label: "归档存储" },
  { value: "deep_archive", label: "深度归档存储" },
] as const;
export type StorageType = (typeof STORAGE_OPTIONS)[number]["value"];

export function getToken(): string {
  return localStorage.getItem(TOKEN_KEY) || "";
}
export function setToken(token: string) {
  localStorage.setItem(TOKEN_KEY, token);
}
export function getAppKey(): string {
  return localStorage.getItem(APP_KEY_KEY) || "";
}
export function setAppKey(appKey: string) {
  localStorage.setItem(APP_KEY_KEY, appKey);
}
export function clearToken() {
  localStorage.removeItem(TOKEN_KEY);
  localStorage.removeItem(APP_KEY_KEY);
  localStorage.removeItem(USERNAME_KEY);
}
export function getUsername(): string {
  return localStorage.getItem(USERNAME_KEY) || "";
}

export class AuthError extends Error {
  constructor() {
    super("凭证无效或已过期，请重新登录");
    this.name = "AuthError";
  }
}

export interface Bucket {
  provider: string;
  name: string;
  domain?: string;
  private: boolean;
}

export type ProviderType = "qiniu" | "aliyun" | "tencent" | "memory";

export interface ProviderConfig {
  type: ProviderType;
  access_key?: string;
  secret_key?: string;
  secret_id?: string;
  region_id?: string;
  use_https?: boolean;
  internal?: boolean;
  endpoint?: string;
  custom_domain?: string;
}

export interface BucketConfig {
  name: string;
  provider: string;
  // remote_name 是云厂商真实桶名;留空则等于 name(如名称 qiniu-agent-resume、
  // 真实桶名 agent-resume)。name 全局唯一,API 只认 name。
  remote_name?: string;
  domain?: string;
  private?: boolean;
  allowed_referers?: string[];
}

export interface SystemConfig {
  providers: Record<string, ProviderConfig>;
  buckets: BucketConfig[];
}

export interface ObjectInfo {
  key: string;
  size?: number;
  etag?: string;
  mime_type?: string;
  last_modified?: string;
  storage_class?: string;
  md5?: string;
  region?: string;
  status?: number;
  restore_status?: number;
  end_user?: string;
  expiration?: number;
  metadata?: Record<string, string>;
}

export interface BucketInfo {
  name: string;
  region?: string;
  domain?: string;
}

export interface ListResult {
  items: ObjectInfo[];
  marker: string;
}

export interface Part {
  index: number;
  size: number;
  sha256?: string;
}

export interface UploadSession {
  id: string;
  bucket: string;
  key: string;
  total_size: number;
  chunk_size: number;
  total_chunks: number;
  mime_type?: string;
  metadata?: Record<string, string>;
  storage_type?: string;
  created_at: string;
  updated_at: string;
  uploaded: Part[];
  missing: number[];
}

export interface UploadToken {
  provider: string;
  token: string;
  expires_at: string;
}

interface RequestOptions {
  method?: string;
  body?: unknown;
  headers?: Record<string, string>;
  rawBody?: BodyInit;
  auth?: boolean;
  // admin=true 时携带登录会话 token(管理接口);默认携带接入密钥(文件接口)。
  admin?: boolean;
}

export async function api<T>(path: string, opts: RequestOptions = {}): Promise<T> {
  const headers: Record<string, string> = { ...opts.headers };
  const cred = opts.admin ? getToken() : getAppKey();
  if (opts.auth !== false && cred) {
    headers["Authorization"] = "Bearer " + cred;
  }
  let body: BodyInit | undefined;
  if (opts.rawBody !== undefined) {
    body = opts.rawBody;
  } else if (opts.body !== undefined) {
    headers["Content-Type"] = "application/json";
    body = JSON.stringify(opts.body);
  }
  const res = await fetch("/api/v1" + path, { method: opts.method || "GET", headers, body });
  if (res.status === 401 && opts.auth !== false) {
    // 会话过期或凭证失效:清空本地 token 并回到登录页。
    clearToken();
    window.location.hash = "#/";
    window.location.reload();
    throw new AuthError();
  }
  if (!res.ok) {
    let msg = res.statusText;
    try {
      const j = await res.json();
      msg = j?.error || msg;
    } catch {
      /* ignore */
    }
    throw new Error(msg);
  }
  if (res.status === 204) {
    return null as T;
  }
  return (await res.json()) as T;
}

export interface LoginResult {
  token: string;
  app_key: string;
  expires_at: string;
}

// login exchanges the admin username/password for a time-limited session
// token plus the admin console's built-in app key. The session token is
// only for 管理接口; 文件接口一律使用 app_key(sk_xxx) 鉴权。
export async function login(username: string, password: string): Promise<LoginResult> {
  const result = await api<LoginResult>("/admin/login", { method: "POST", body: { username, password }, auth: false });
  localStorage.setItem(USERNAME_KEY, username);
  setToken(result.token);
  setAppKey(result.app_key);
  return result;
}

// escapeObject builds the encoded "bucket/key..." path suffix shared by
// the file management endpoints. Buckets are globally unique, so the
// provider is never part of the API surface.
export function escapeObject(bucket: string, key: string): string {
  return [bucket, ...key.split("/").map(encodeURIComponent)].join("/");
}

export async function mintURL(
  bucket: string,
  key: string,
  expiresSeconds?: number,
  download?: boolean
): Promise<string> {
  const q = new URLSearchParams();
  if (expiresSeconds) q.set("expires", String(expiresSeconds));
  if (download) q.set("download", "1");
  const qs = q.toString();
  const data = await api<{ url: string }>(`/url/${escapeObject(bucket, key)}${qs ? `?${qs}` : ""}`);
  return data.url;
}

export async function listBuckets(): Promise<Bucket[]> {
  const data = await api<{ buckets: Bucket[] }>("/buckets", { admin: true });
  return data.buckets || [];
}

// listProviderBuckets enumerates the buckets on a provider account
// (qiniu/aliyun/tencent). Providers without this capability return 501.
export async function listProviderBuckets(provider: string): Promise<BucketInfo[]> {
  const data = await api<{ buckets: BucketInfo[] }>(`/providers/${encodeURIComponent(provider)}/buckets`, { admin: true });
  return data.buckets || [];
}

export interface ObjectRef {
  bucket: string;
  key: string;
}

export async function createFolder(bucket: string, key: string): Promise<{ object: ObjectInfo }> {
  return api(`/folders/${escapeObject(bucket, key)}`, { method: "PUT" });
}

export async function copyObject(src: ObjectRef, dst: ObjectRef): Promise<{ copied: number }> {
  return api("/ops/copy", { method: "POST", body: { src, dst } });
}

export async function moveObject(src: ObjectRef, dst: ObjectRef): Promise<{ moved: number }> {
  return api("/ops/move", { method: "POST", body: { src, dst } });
}

export async function getSystemConfig(): Promise<SystemConfig> {
  return api<SystemConfig>("/admin/config", { admin: true });
}

export async function saveSystemConfig(dc: SystemConfig): Promise<SystemConfig> {
  return api<SystemConfig>("/admin/config", { method: "PUT", body: dc, admin: true });
}

// ---- 接入密钥（App Key）----
// 外部系统用 sk_ 开头的密钥调用文件接口，替代把完整的 Admin Token
// 暴露给第三方。每把 key 绑定全局唯一 bucket + 权限(读/写/删/管理)。

export const PERM_OPTIONS = [
  { value: "read", label: "读（列表 / 下载 / 元数据）" },
  { value: "write", label: "写（上传 / 建目录 / 直传凭证）" },
  { value: "delete", label: "删（删除文件）" },
  { value: "manage", label: "管理（复制 / 移动，含以上全部）" },
] as const;

export interface AppKeyBucketPerm {
  bucket: string;
  perms: string[];
}

export interface AppKey {
  id: string;
  name: string;
  enabled: boolean;
  secret_available: boolean;
  buckets: AppKeyBucketPerm[];
  expires_at?: string;
  created_at: string;
  updated_at: string;
}

export interface AppKeyInput {
  name: string;
  enabled: boolean;
  buckets: AppKeyBucketPerm[];
  expires_at?: string | null;
}

export interface AppKeyCreateResult {
  key: AppKey;
  secret: string;
  warning: string;
}

export async function listAppKeys(): Promise<AppKey[]> {
  const data = await api<{ keys: AppKey[] }>("/admin/keys", { admin: true });
  return data.keys || [];
}

export async function createAppKey(input: AppKeyInput): Promise<AppKeyCreateResult> {
  return api<AppKeyCreateResult>("/admin/keys", { method: "POST", body: input, admin: true });
}

export async function getAppKeySecret(id: string): Promise<string> {
  const data = await api<{ secret: string }>(`/admin/keys/${encodeURIComponent(id)}/secret`, { admin: true });
  return data.secret;
}

export async function updateAppKey(id: string, input: AppKeyInput): Promise<AppKey> {
  const data = await api<{ key: AppKey }>(`/admin/keys/${encodeURIComponent(id)}`, { method: "PUT", body: input, admin: true });
  return data.key;
}

export async function deleteAppKey(id: string): Promise<void> {
  await api(`/admin/keys/${encodeURIComponent(id)}`, { method: "DELETE", admin: true });
}
