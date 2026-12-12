// 文件管理页:目录浏览 / 搜索 / 上传 / 预览 / 属性 / 复制移动 / 删除。
// 弹窗与行操作菜单拆到 src/components 与 src/lib,本页只保留列表状态与请求编排。
import { useCallback, useEffect, useRef, useState } from "react";
import { useNavigate, useParams } from "react-router-dom";
import {
  App, Breadcrumb, Button, Card, Dropdown, Input, Menu, Skeleton, Space, Spin, Table, Tag, Tooltip, Typography,
  type TableProps,
} from "antd";
import {
  CloudUploadOutlined, CopyOutlined, DeleteOutlined, DownloadOutlined, EyeOutlined, FolderAddOutlined,
  LinkOutlined, MoreOutlined, ReloadOutlined, SwapOutlined,
} from "@ant-design/icons";
import { Bucket, ListResult, ObjectInfo, api, escapeObject, listBuckets, mintURL } from "../api/client";
import CopyMoveModal, { OpTarget } from "../components/CopyMoveModal";
import FilePropertiesModal, { StatState } from "../components/FilePropertiesModal";
import ImageThumb from "../components/ImageThumb";
import NewFolderModal from "../components/NewFolderModal";
import PreviewModal, { PreviewState } from "../components/PreviewModal";
import UploadModal from "../components/UploadModal";
import { copyText } from "../lib/clipboard";
import { RowActions, buildRowMenu } from "../lib/fileActions";
import { STORAGE_COLORS, STORAGE_LABELS, fileVisual, fmtSize, previewKind } from "../lib/fileMeta";

// PARENT_KEY 是列表顶部的“返回上一级”伪行。当前目录的目录标记对象
// （key 等于当前 prefix，例如七牛的 resume/）会被过滤掉，避免出现一个
// 空名字的文件夹行点击后无反应；统一用这一行返回上一级，行为像文件管理器。
const PARENT_KEY = "__parent__";

export default function FilesPage() {
  const { bucket = "" } = useParams();
  const navigate = useNavigate();
  const { message, modal } = App.useApp();
  const [prefix, setPrefix] = useState("");
  const [files, setFiles] = useState<ObjectInfo[]>([]);
  const [marker, setMarker] = useState("");
  const [loading, setLoading] = useState(false);
  const [loadingMore, setLoadingMore] = useState(false);
  const [searchText, setSearchText] = useState("");
  const [searching, setSearching] = useState(false);
  const [searchBusy, setSearchBusy] = useState(false);
  const [searchItems, setSearchItems] = useState<ObjectInfo[]>([]);
  const [preview, setPreview] = useState<PreviewState | null>(null);
  const [stat, setStat] = useState<StatState | null>(null);
  const [buckets, setBuckets] = useState<Bucket[]>([]);
  const [newFolderOpen, setNewFolderOpen] = useState(false);
  const [opTarget, setOpTarget] = useState<OpTarget | null>(null);
  const [uploadOpen, setUploadOpen] = useState(false);
  const [ctxMenu, setCtxMenu] = useState<{ x: number; y: number; row: ObjectInfo } | null>(null);
  const [selectedKeys, setSelectedKeys] = useState<string[]>([]);
  const [selectedRows, setSelectedRows] = useState<ObjectInfo[]>([]);
  const sentinelRef = useRef<HTMLDivElement>(null);

  useEffect(() => {
    listBuckets()
      .then(setBuckets)
      .catch((e) => message.error(e.message));
  }, [message]);

  const load = useCallback(
    async (p: string, m: string, append = false) => {
      if (append) {
        setLoadingMore(true);
      } else {
        setLoading(true);
        setLoadingMore(false);
      }
      try {
        const q = new URLSearchParams();
        if (p) q.set("prefix", p);
        if (m) q.set("marker", m);
        q.set("limit", "100");
        q.set("folder", "1");
        const data = await api<ListResult>(`/buckets/${encodeURIComponent(bucket)}/files?${q}`);
        const children = (data.items || []).filter((x) => x.key !== p);
        const folders = children.filter((x) => x.key.endsWith("/"));
        const others = children.filter((x) => !x.key.endsWith("/"));
        const parentRow: ObjectInfo[] =
          !append && p ? [{ key: PARENT_KEY, size: 0, mime_type: "application/x-directory" }] : [];
        const next = [...parentRow, ...folders, ...others];
        setFiles((prev) => (append ? [...prev, ...next] : next));
        setMarker(data.marker || "");
      } catch (e) {
        message.error(e instanceof Error ? e.message : "加载失败");
      } finally {
        setLoading(false);
        setLoadingMore(false);
      }
    },
    [bucket, message]
  );

  useEffect(() => {
    setPrefix("");
    load("", "");
  }, [bucket, load]);

  const clearSearch = () => {
    setSearchText("");
    setSearching(false);
    setSearchItems([]);
  };

  // 搜索:在当前目录下递归扫描(最多 10 页 x 200 条),按文件名子串匹配,
  // 结果平铺在表格中展示,点击仍可预览/下载/进入文件夹。
  const runSearch = useCallback(
    async (raw: string) => {
      const q = raw.trim();
      if (!q) {
        clearSearch();
        load(prefix, "");
        return;
      }
      setSearchText(q);
      setSearchBusy(true);
      setSearching(true);
      const query = q.toLowerCase();
      const base = prefix;
      const collected: ObjectInfo[] = [];
      let marker = "";
      try {
        for (let page = 0; page < 10; page++) {
          const qp = new URLSearchParams();
          qp.set("prefix", base);
          if (marker) qp.set("marker", marker);
          qp.set("limit", "200");
          const data = await api<ListResult>(`/buckets/${encodeURIComponent(bucket)}/files?${qp}`);
          for (const it of data.items || []) {
            if (it.key.slice(base.length).toLowerCase().includes(query)) collected.push(it);
          }
          marker = data.marker || "";
          if (!marker) break;
        }
        setSearchItems(collected);
      } catch (e) {
        message.error(e instanceof Error ? e.message : "搜索失败");
      } finally {
        setSearchBusy(false);
      }
    },
    [bucket, prefix, load, message]
  );

  const enterFolder = (key: string) => {
    clearSearch();
    clearSelection();
    setPrefix(key);
    load(key, "");
  };

  const goUp = () => {
    clearSearch();
    clearSelection();
    const parent = prefix.replace(/[^/]*\/$/, "");
    setPrefix(parent);
    load(parent, "");
  };

  const goTo = (target: string) => {
    clearSearch();
    clearSelection();
    setPrefix(target);
    load(target, "");
  };

  const clearSelection = () => {
    setSelectedKeys([]);
    setSelectedRows([]);
  };

  const openPreview = async (key: string) => {
    const kind = previewKind(key);
    if (!kind) return;
    try {
      const url = await mintURL(bucket, key);
      setPreview({ kind, url, name: key });
    } catch (e) {
      message.error(e instanceof Error ? e.message : "生成预览链接失败");
    }
  };

  const download = async (key: string) => {
    try {
      const url = await mintURL(bucket, key, undefined, true);
      // 同源签名链接用 <a download> 触发浏览器强制下载,带原始文件名。
      const a = document.createElement("a");
      a.href = url;
      a.download = key.split("/").pop() || "download";
      document.body.appendChild(a);
      a.click();
      a.remove();
    } catch (e) {
      message.error(e instanceof Error ? e.message : "生成链接失败");
    }
  };

  const copyLink = async (key: string) => {
    try {
      const url = await mintURL(bucket, key);
      await copyText(url);
      message.success("签名链接已复制（默认有效期）");
    } catch (e) {
      message.error(e instanceof Error ? e.message : "生成链接失败");
    }
  };

  const remove = async (key: string) => {
    try {
      const body = await api<{ deleted?: string; deleted_folder?: string; objects?: number }>(
        `/files/${escapeObject(bucket, key)}`,
        { method: "DELETE" }
      );
      if (body.deleted_folder) {
        message.success(`已删除文件夹 ${body.deleted_folder}（${body.objects} 个对象）`);
      } else {
        message.success("已删除");
      }
      load(prefix, "");
    } catch (e) {
      message.error(e instanceof Error ? e.message : "删除失败");
    }
  };

  const showStat = async (key: string) => {
    try {
      const [metaRes, link] = await Promise.all([
        api<{ object: ObjectInfo }>(`/meta/${escapeObject(bucket, key)}`),
        mintURL(bucket, key).catch(() => null),
      ]);
      setStat({
        object: metaRes.object,
        link,
        name: key.slice(prefix.length).replace(/\/$/, ""),
        isFolder: key.endsWith("/"),
      });
    } catch (e) {
      message.error(e instanceof Error ? e.message : "查询失败");
    }
  };

  const openRename = (row: ObjectInfo) => {
    const name = row.key.endsWith("/")
      ? row.key.slice(prefix.length).replace(/\/$/, "")
      : row.key.slice(prefix.length);
    setOpTarget({ mode: "rename", srcKey: row.key, srcName: name, isFolder: row.key.endsWith("/") });
  };

  const openCopyMove = (row: ObjectInfo, mode: "copy" | "move") => {
    const name = row.key.endsWith("/")
      ? row.key.slice(prefix.length).replace(/\/$/, "")
      : row.key.slice(prefix.length);
    setOpTarget({ mode, srcKey: row.key, srcName: name, isFolder: row.key.endsWith("/") });
  };

  const confirmDelete = (row: ObjectInfo) => {
    const isFolder = row.key.endsWith("/");
    modal.confirm({
      title: isFolder ? `删除文件夹 ${row.key}?` : `删除文件 ${row.key}?`,
      content: isFolder ? "文件夹内所有文件会一并删除,不可恢复" : undefined,
      okText: "删除",
      okButtonProps: { danger: true },
      onOk: () => remove(row.key),
    });
  };

  // 批量删除:逐项调用删除接口(文件夹递归),完成后刷新并退出多选。
  const batchDelete = () => {
    const rows = selectedRows;
    if (!rows.length) return;
    modal.confirm({
      title: `删除选中的 ${rows.length} 项?`,
      content: "文件夹会递归删除其下所有对象,不可恢复",
      okText: "删除",
      okButtonProps: { danger: true },
      onOk: async () => {
        let ok = 0;
        let failed = 0;
        for (const row of rows) {
          try {
            await api(`/files/${escapeObject(bucket, row.key)}`, { method: "DELETE" });
            ok++;
          } catch {
            failed++;
          }
        }
        if (failed) message.warning(`删除完成：成功 ${ok} 项，失败 ${failed} 项`);
        else message.success(`已删除 ${ok} 项`);
        clearSelection();
        if (searching) runSearch(searchText);
        else load(prefix, "");
      },
    });
  };

  // 批量复制 / 移动:一次选中多项,弹窗里选目标 bucket 与文件夹。
  const batchCopyMove = (mode: "copy" | "move") => {
    const rows = selectedRows;
    if (!rows.length) return;
    setOpTarget({
      mode,
      srcKey: "",
      srcName: "",
      isFolder: false,
      srcKeys: rows.map((r) => r.key),
    });
  };

  const rowActions: RowActions = {
    onProps: (row) => showStat(row.key),
    onPreview: (row) => openPreview(row.key),
    onDownload: (row) => download(row.key),
    onLink: (row) => copyLink(row.key),
    onRename: (row) => openRename(row),
    onCopy: (row) => openCopyMove(row, "copy"),
    onMove: (row) => openCopyMove(row, "move"),
    onDelete: (row) => confirmDelete(row),
  };

  const openRow = (row: ObjectInfo) => {
    if (row.key === PARENT_KEY) {
      goUp();
      return;
    }
    if (row.key.endsWith("/")) enterFolder(row.key);
    else if (previewKind(row.key)) openPreview(row.key);
    else download(row.key);
  };

  const columns: TableProps<ObjectInfo>["columns"] = [
    {
      title: "名称",
      dataIndex: "key",
      render: (_, row) => {
        if (row.key === PARENT_KEY) {
          return (
            <Space>
              <span
                style={{
                  width: 34,
                  height: 34,
                  borderRadius: 8,
                  display: "inline-flex",
                  alignItems: "center",
                  justifyContent: "center",
                  fontSize: 18,
                  background: "linear-gradient(135deg,#e6f4ff,#bae0ff)",
                }}
              >
                ⬆️
              </span>
              <Typography.Text strong>.. 返回上一级</Typography.Text>
            </Space>
          );
        }
        const isFolder = row.key.endsWith("/");
        const name = isFolder ? row.key.slice(prefix.length).replace(/\/$/, "") : row.key.slice(prefix.length);
        const kind = previewKind(row.key);
        const visual = fileVisual(row.key);
        return (
          <Space>
            <span
              style={{
                width: 34,
                height: 34,
                borderRadius: 8,
                overflow: "hidden",
                display: "inline-flex",
                alignItems: "center",
                justifyContent: "center",
                flexShrink: 0,
                fontSize: 18,
                background: isFolder
                  ? "linear-gradient(135deg,#fffbe6,#ffe58f)"
                  : kind === "image"
                    ? undefined
                    : visual.bg,
              }}
            >
              {isFolder ? (
                "📁"
              ) : kind === "image" ? (
                <ImageThumb bucket={bucket} objectKey={row.key} name={name} />
              ) : (
                visual.glyph
              )}
            </span>
            <Typography.Text strong={isFolder} style={{ wordBreak: "break-all" }}>
              {name}
            </Typography.Text>
          </Space>
        );
      },
    },
    {
      title: "大小",
      width: 120,
      render: (_, row) => (row.key === PARENT_KEY || row.key.endsWith("/") ? "-" : fmtSize(row.size)),
    },
    {
      title: "类型",
      width: 160,
      render: (_, row) =>
        row.key === PARENT_KEY || row.key.endsWith("/") ? (
          <Tag>文件夹</Tag>
        ) : row.storage_class ? (
          <Tag color={STORAGE_COLORS[row.storage_class]}>{STORAGE_LABELS[row.storage_class] || row.storage_class}</Tag>
        ) : (
          "-"
        ),
    },
    {
      title: "操作",
      width: 150,
      render: (_, row) => {
        if (row.key === PARENT_KEY) return null;
        const kind = previewKind(row.key);
        const isFolder = row.key.endsWith("/");
        return (
          <Space size={4} onClick={(e) => e.stopPropagation()}>
            {kind && (
              <Tooltip title="预览">
                <Button size="small" type="text" icon={<EyeOutlined />} onClick={() => openPreview(row.key)} />
              </Tooltip>
            )}
            {!isFolder && (
              <Tooltip title="下载">
                <Button size="small" type="text" icon={<DownloadOutlined />} onClick={() => download(row.key)} />
              </Tooltip>
            )}
            {!isFolder && (
              <Tooltip title="复制签名链接">
                <Button size="small" type="text" icon={<LinkOutlined />} onClick={() => copyLink(row.key)} />
              </Tooltip>
            )}
            <Dropdown menu={buildRowMenu(row, rowActions)} trigger={["click"]} getPopupContainer={() => document.body}>
              <Button size="small" type="text" icon={<MoreOutlined />} title="更多" />
            </Dropdown>
          </Space>
        );
      },
    },
  ];

  // 无分页按钮:滚动接近底部时自动加载下一页(marker 续传)。
  const loadMore = useCallback(() => {
    if (searching || !marker || loadingMore || loading) return;
    load(prefix, marker, true);
  }, [searching, marker, loadingMore, loading, prefix, load]);

  const loadMoreRef = useRef(loadMore);
  loadMoreRef.current = loadMore;

  useEffect(() => {
    const el = sentinelRef.current;
    if (!el) return;
    const obs = new IntersectionObserver(
      (entries) => {
        if (entries.some((e) => e.isIntersecting)) loadMoreRef.current();
      },
      { rootMargin: "300px" }
    );
    obs.observe(el);
    return () => obs.disconnect();
  }, [files.length]);

  const crumbs = prefix ? prefix.replace(/\/$/, "").split("/") : [];
  const breadcrumbItems = [
    { title: <a onClick={() => navigate("/")}>Buckets</a> },
    { title: bucket },
    ...crumbs.map((part, i) => ({
      title: (
        <a onClick={() => goTo(crumbs.slice(0, i + 1).join("/") + "/")}>{part}</a>
      ),
    })),
  ];

  return (
    <Space direction="vertical" style={{ width: "100%" }} size={16}>
      <Breadcrumb items={breadcrumbItems} />
      <Card size="small" title={`文件管理：${bucket}${prefix ? " / " + prefix : ""}`}>
        <Space wrap style={{ marginBottom: 12 }}>
          <Button type="primary" icon={<CloudUploadOutlined />} onClick={() => setUploadOpen(true)}>
            上传文件
          </Button>
          <Button onClick={() => goTo("")}>根目录</Button>
          <Button disabled={!prefix} onClick={goUp}>上一级</Button>
          <Button icon={<FolderAddOutlined />} onClick={() => setNewFolderOpen(true)}>新建文件夹</Button>
          <Input.Search
            allowClear
            placeholder="搜索文件名"
            value={searchText}
            onChange={(e) => {
              setSearchText(e.target.value);
              if (!e.target.value) {
                clearSearch();
                load(prefix, "");
              }
            }}
            onSearch={runSearch}
            style={{ width: 240 }}
          />
          <Button
            icon={<ReloadOutlined />}
            onClick={() => {
              clearSearch();
              load(prefix, "");
            }}
          >
            刷新
          </Button>
          <Typography.Text type="secondary" className="fs-key">
            单击行进入文件夹 / 媒体文件单击预览、其他文件单击下载;右击行查看属性
          </Typography.Text>
        </Space>
        {selectedKeys.length > 0 && (
          <div
            style={{
              marginBottom: 12,
              padding: "8px 12px",
              background: "#f0f5ff",
              borderRadius: 8,
              display: "flex",
              alignItems: "center",
              gap: 12,
              flexWrap: "wrap",
            }}
          >
            <Typography.Text strong>已选 {selectedKeys.length} 项</Typography.Text>
            <Button size="small" icon={<CopyOutlined />} onClick={() => batchCopyMove("copy")}>
              批量复制
            </Button>
            <Button size="small" icon={<SwapOutlined />} onClick={() => batchCopyMove("move")}>
              批量移动
            </Button>
            <Button size="small" danger icon={<DeleteOutlined />} onClick={batchDelete}>
              批量删除
            </Button>
            <Button size="small" type="text" onClick={clearSelection}>
              取消选择
            </Button>
          </div>
        )}
        {loading ? (
          <Skeleton active paragraph={{ rows: 8 }} />
        ) : (
          <Table<ObjectInfo>
            size="middle"
            rowKey="key"
            rowSelection={{
              selectedRowKeys: selectedKeys,
              onChange: (keys, rows) => {
                setSelectedKeys(keys as string[]);
                setSelectedRows(rows.filter((r) => r.key !== PARENT_KEY));
              },
              getCheckboxProps: (row) => ({ disabled: row.key === PARENT_KEY }),
            }}
            columns={columns}
            dataSource={searching ? searchItems : files}
            loading={searchBusy}
            pagination={false}
            locale={{ emptyText: searching ? "未找到匹配的文件" : "该目录为空" }}
            onRow={(row) => ({
              onClick: () => openRow(row),
              onContextMenu: (e) => {
                if (row.key === PARENT_KEY) return;
                e.preventDefault();
                setCtxMenu({ x: e.clientX, y: e.clientY, row });
              },
              style: { cursor: "pointer" },
            })}
          />
        )}
        {marker && !searching && <div ref={sentinelRef} style={{ height: 1 }} />}
        {loadingMore && (
          <div style={{ textAlign: "center", marginTop: 12 }}>
            <Spin size="small" />
          </div>
        )}
      </Card>

      <UploadModal
        open={uploadOpen}
        bucket={bucket}
        prefix={prefix}
        onClose={() => setUploadOpen(false)}
        onUploaded={() => load(prefix, "")}
      />
      <PreviewModal preview={preview} onClose={() => setPreview(null)} />
      <FilePropertiesModal stat={stat} onClose={() => setStat(null)} />
      <NewFolderModal
        open={newFolderOpen}
        bucket={bucket}
        prefix={prefix}
        onClose={() => setNewFolderOpen(false)}
        onDone={() => load(prefix, "")}
      />
      <CopyMoveModal
        opTarget={opTarget}
        sourceBucket={bucket}
        buckets={buckets}
        defaultFolder={prefix}
        onClose={() => setOpTarget(null)}
        onDone={() => {
          clearSelection();
          load(prefix, "");
        }}
      />

      {ctxMenu && (
        <>
          <div
            style={{ position: "fixed", inset: 0, zIndex: 1000 }}
            onClick={() => setCtxMenu(null)}
            onContextMenu={(e) => {
              e.preventDefault();
              setCtxMenu(null);
            }}
          />
          <div
            style={{
              position: "fixed",
              left: ctxMenu.x,
              top: ctxMenu.y,
              zIndex: 1001,
              background: "#fff",
              borderRadius: 8,
              boxShadow: "0 6px 16px rgba(0,0,0,.12), 0 3px 6px -4px rgba(0,0,0,.1)",
              padding: 4,
              minWidth: 168,
            }}
          >
            <Menu
              items={buildRowMenu(ctxMenu.row, rowActions).items}
              onClick={() => setCtxMenu(null)}
              style={{ border: "none", boxShadow: "none" }}
            />
          </div>
        </>
      )}
    </Space>
  );
}
