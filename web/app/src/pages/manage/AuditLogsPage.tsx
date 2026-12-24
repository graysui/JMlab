import { apiFetch } from "../../lib/api";
import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { Link } from "react-router-dom";
import { AuditLogRecord } from "../../lib/appShared";

const actionFilterOptions: Array<{ value: string; label: string }> = [
  { value: "", label: "全部操作" },
  { value: "generate_module_ranking", label: "发起模块榜单同步" },
  { value: "task_succeeded", label: "后台任务执行完成" },
  { value: "task_failed", label: "后台任务执行失败" },
  { value: "playback_start", label: "开始播放" },
  { value: "playback_stop", label: "停止播放" },
  { value: "playback_failed", label: "播放失败" },
  { value: "module_status_changed", label: "模块运行状态变化" },
  { value: "invoke_module_action", label: "执行模块管理操作" },
  { value: "configure_module", label: "保存模块配置" },
  { value: "install_module_package", label: "安装或更新本地模块包" },
  { value: "inspect_module_package", label: "读取并校验模块包" },
  { value: "reload_modules", label: "刷新模块运行状态" },
  { value: "uninstall_module", label: "卸载模块" },
  { value: "update_module_ranking_schedule", label: "修改模块榜单定时计划" },
  { value: "retry_task", label: "重新排队后台任务" },
  { value: "cancel_task", label: "取消后台任务" },
  { value: "create_library", label: "创建媒体库" },
  { value: "update_library", label: "修改媒体库设置" },
  { value: "delete_library", label: "删除媒体库" },
  { value: "set_library_permissions", label: "配置媒体库权限" },
  { value: "import_module_media", label: "通过模块导入作品" },
  { value: "sync_item", label: "发起作品同步" },
  { value: "update_item", label: "编辑作品信息" },
  { value: "update_playback_source", label: "更新作品播放源" },
  { value: "create_user", label: "创建用户账号" },
  { value: "update_user", label: "修改用户信息" },
  { value: "update_preferences", label: "修改个人偏好设置" },
  { value: "backup_started", label: "启动系统备份" },
  { value: "backup_completed", label: "完成系统备份" },
  { value: "restore_backup", label: "恢复备份数据" },
  { value: "login", label: "登录系统" },
  { value: "logout", label: "退出登录" },
];

const resourceFilterOptions: Array<{ value: string; label: string }> = [
  { value: "", label: "全部对象" },
  { value: "module", label: "扩展模块" },
  { value: "task", label: "后台任务" },
  { value: "media_item", label: "媒体作品" },
  { value: "library", label: "媒体库" },
  { value: "playback_source", label: "播放源" },
  { value: "virtual_item", label: "作品记录" },
  { value: "collection", label: "合集" },
  { value: "user", label: "用户账号" },
  { value: "session", label: "登录会话" },
  { value: "backup_run", label: "备份任务" },
  { value: "backup_target", label: "备份目标" },
  { value: "database", label: "系统数据库" },
];

const fallbackResultLabels: Record<string, string> = {
  success: "成功",
  succeeded: "成功",
  partial: "部分成功",
  failed: "失败",
  error: "失败",
};

function formatCompactTimestamp(iso: string): string {
  const date = new Date(iso);
  if (Number.isNaN(date.getTime())) return iso;
  const pad = (n: number) => String(n).padStart(2, "0");
  return `${date.getFullYear()}-${pad(date.getMonth() + 1)}-${pad(date.getDate())} ${pad(date.getHours())}:${pad(date.getMinutes())}:${pad(date.getSeconds())}`;
}

function formatLogLine(item: AuditLogRecord): string {
  const time = formatCompactTimestamp(item.createdAt);
  const resultLabel = item.resultLabel || fallbackResultLabels[item.result] || item.result || "未知";
  if (item.summary) {
    return `[${time}] [${resultLabel}] ${item.summary}`;
  }
  const actor = item.actorName || item.actorUsername || (item.actorUserId ? `用户 ${item.actorUserId}` : "系统后台");
  const actionLabel = item.actionLabel || item.action;
  const target = item.resourceId ? `（${item.resourceId}）` : "";
  return `[${time}] [${resultLabel}] ${actor} ${actionLabel}${target}`;
}

export function AuditLogsPage() {
  const [items, setItems] = useState<AuditLogRecord[]>([]);
  const [total, setTotal] = useState(0);
  const [action, setAction] = useState("");
  const [resourceType, setResourceType] = useState("");
  const [keyword, setKeyword] = useState("");
  const [result, setResult] = useState("");
  const [from, setFrom] = useState("");
  const [to, setTo] = useState("");
  const [limit, setLimit] = useState(100);
  const [offset, setOffset] = useState(0);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState("");
  const [notice, setNotice] = useState("");
  const requestSeq = useRef(0);

  const loadLogs = useCallback(async () => {
    const seq = ++requestSeq.current;
    setLoading(true);
    try {
      const params = new URLSearchParams({ limit: String(limit), offset: String(offset) });
      if (action) params.set("action", action);
      if (resourceType) params.set("resourceType", resourceType);
      if (keyword.trim()) params.set("keyword", keyword.trim());
      if (result) params.set("result", result);
      if (from) params.set("from", new Date(from).toISOString());
      if (to) params.set("to", new Date(to).toISOString());
      const response = await apiFetch<{ items: AuditLogRecord[]; total: number }>(`/api/v1/audit-logs?${params.toString()}`);
      if (seq !== requestSeq.current) return;
      setItems(response.items);
      setTotal(response.total);
      setError("");
    } catch (requestError) {
      if (seq !== requestSeq.current) return;
      setError(requestError instanceof Error ? requestError.message : "读取运行日志失败");
    } finally {
      if (seq === requestSeq.current) setLoading(false);
    }
  }, [limit, offset, action, resourceType, keyword, result, from, to]);

  useEffect(() => {
    void loadLogs();
  }, [loadLogs]);

  const pages = Math.max(1, Math.ceil(total / limit));
  const page = Math.floor(offset / limit) + 1;
  const logText = useMemo(() => items.map(formatLogLine).join("\n"), [items]);

  async function copyLogs() {
    setNotice("");
    try {
      await navigator.clipboard.writeText(logText);
      setNotice("已复制当前页运行日志。");
    } catch {
      setError("浏览器未授予剪贴板权限，请使用导出文本功能。");
    }
  }

  function exportLogs() {
    setNotice("");
    const blob = new Blob([logText], { type: "text/plain;charset=utf-8" });
    const url = URL.createObjectURL(blob);
    const anchor = document.createElement("a");
    anchor.href = url;
    anchor.download = `JMlab-运行日志-第${page}页.txt`;
    document.body.appendChild(anchor);
    anchor.click();
    anchor.remove();
    URL.revokeObjectURL(url);
    setNotice("已导出当前页运行日志文本文件。");
  }

  function resetFilters() {
    setAction("");
    setResourceType("");
    setKeyword("");
    setResult("");
    setFrom("");
    setTo("");
    setOffset(0);
    setNotice("");
  }

  const hasFilters = Boolean(action || resourceType || keyword.trim() || result || from || to);

  return (
    <section className="content-card management-page run-log-page">
      <div className="relation-page-heading">
        <div>
          <p className="eyebrow">日志中心</p>
          <h1>运行日志</h1>
          <p className="muted">简明记录宿主、模块运行状态、榜单同步获取数量、播放记录与报错信息（新记录在前）。</p>
        </div>
        <div className="table-actions">
          <button type="button" className="ghost-button" onClick={() => void loadLogs()}>刷新日志</button>
          <Link to="/manage" className="ghost-button">返回概览</Link>
        </div>
      </div>

      <div className="admin-filter-bar run-log-filters">
        <label>
          操作类型
          <select value={action} onChange={(event) => { setAction(event.target.value); setOffset(0); }}>
            {actionFilterOptions.map((option) => (
              <option key={option.value || "all"} value={option.value}>{option.label}</option>
            ))}
          </select>
        </label>
        <label>
          对象类型
          <select value={resourceType} onChange={(event) => { setResourceType(event.target.value); setOffset(0); }}>
            {resourceFilterOptions.map((option) => (
              <option key={option.value || "all"} value={option.value}>{option.label}</option>
            ))}
          </select>
        </label>
        <label>
          执行结果
          <select value={result} onChange={(event) => { setResult(event.target.value); setOffset(0); }}>
            <option value="">全部结果</option>
            <option value="success">成功</option>
            <option value="partial">部分成功</option>
            <option value="failed">失败</option>
          </select>
        </label>
        <label>
          关键词筛选
          <input
            type="search"
            placeholder="模块、影片、用户或错误关键词"
            value={keyword}
            onChange={(event) => { setKeyword(event.target.value); setOffset(0); }}
          />
        </label>
        <label>
          开始时间
          <input type="datetime-local" value={from} onChange={(event) => { setFrom(event.target.value); setOffset(0); }} />
        </label>
        <label>
          结束时间
          <input type="datetime-local" value={to} onChange={(event) => { setTo(event.target.value); setOffset(0); }} />
        </label>
        <label>
          每页条数
          <select value={limit} onChange={(event) => { setLimit(Number(event.target.value)); setOffset(0); }}>
            <option value={50}>50 条</option>
            <option value={100}>100 条</option>
            <option value={200}>200 条</option>
          </select>
        </label>
        {hasFilters && (
          <button type="button" className="ghost-button compact-button" onClick={resetFilters}>
            清空筛选
          </button>
        )}
      </div>

      {error && <p className="form-error" role="alert">{error}</p>}
      {notice && <p className="form-success" role="status">{notice}</p>}

      {loading && items.length === 0 ? (
        <p className="muted">正在加载运行日志…</p>
      ) : items.length === 0 ? (
        <div className="empty-card">
          <h3>暂无运行日志</h3>
          <p className="muted">{hasFilters ? "没有符合当前筛选条件的日志记录，请调整或清空筛选条件。" : "系统尚未产生可展示的运行记录。"}</p>
          {hasFilters && <button type="button" className="ghost-button" onClick={resetFilters}>清空筛选条件</button>}
        </div>
      ) : (
        <section className="run-log-sheet" aria-label="系统运行日志文本框">
          <div className="run-log-toolbar">
            <span className="muted">
              共 {total} 条 · 第 {page} / {pages} 页（本页 {items.length} 条）{loading ? " · 更新中…" : ""}
            </span>
            <div className="table-actions">
              <button type="button" className="ghost-button compact-button" onClick={() => void copyLogs()}>复制日志</button>
              <button type="button" className="ghost-button compact-button" onClick={exportLogs}>导出文本</button>
            </div>
          </div>

          <label className="run-log-box-label">
            <span className="sr-only">运行日志记录列表</span>
            <textarea
              className="run-log-textarea"
              readOnly
              wrap="off"
              rows={Math.min(30, Math.max(12, items.length + 1))}
              value={logText}
              aria-label="运行日志记录"
            />
          </label>

          <div className="pagination-bar">
            <span className="muted">共 {total} 条 · 第 {page}/{pages} 页</span>
            <div className="table-actions">
              <button type="button" className="ghost-button compact-button" disabled={offset === 0} onClick={() => setOffset(Math.max(0, offset - limit))}>上一页</button>
              <button type="button" className="ghost-button compact-button" disabled={offset + limit >= total} onClick={() => setOffset(offset + limit)}>下一页</button>
            </div>
          </div>
        </section>
      )}
    </section>
  );
}

export function formatAuditMetadata(value: unknown): string {
  try {
    const encoded = JSON.stringify(value);
    return encoded && encoded !== "{}" ? encoded : "—";
  } catch {
    return "—";
  }
}
