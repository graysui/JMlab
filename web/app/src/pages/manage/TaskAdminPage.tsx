import { apiFetch } from "../../lib/api";
import { FormEvent, useCallback, useEffect, useRef, useState } from "react";
import { Link } from "react-router-dom";
import {
  TaskRecord,
  BackupRunRecord,
  taskStatusLabels,
  formatTaskTypeLabel,
  formatTaskErrorCode,
} from "../../lib/appShared";

const taskTypeFilterOptions: Array<{ value: string; label: string }> = [
  { value: "", label: "全部类型" },
  { value: "generate_ranking", label: "同步模块榜单" },
  { value: "sync_item", label: "同步作品信息" },
  { value: "backup", label: "系统备份" },
];

const taskStatusFilterOptions: Array<{ value: string; label: string }> = [
  { value: "", label: "全部状态" },
  { value: "queued", label: "排队中" },
  { value: "running", label: "运行中" },
  { value: "succeeded", label: "已完成" },
  { value: "partial", label: "部分完成" },
  { value: "failed", label: "失败" },
  { value: "cancelled", label: "已取消" },
];

function formatTime(value?: string): string {
  if (!value) return "—";
  const date = new Date(value);
  if (Number.isNaN(date.getTime())) return value;
  return date.toLocaleString("zh-CN", { hour12: false });
}

function formatBackupTargetType(targetType: string): string {
  if (targetType === "local") return "本地目录";
  if (targetType === "webdav") return "网络存储（WebDAV）";
  if (targetType === "git") return "代码仓库（Git）";
  return "其他目标";
}

function formatBytes(bytes?: number): string {
  const size = bytes ?? 0;
  if (size < 1024) return `${size} 字节`;
  if (size < 1024 * 1024) return `${(size / 1024).toFixed(1)} KB`;
  if (size < 1024 * 1024 * 1024) return `${(size / (1024 * 1024)).toFixed(2)} MB`;
  return `${(size / (1024 * 1024 * 1024)).toFixed(2)} GB`;
}

export function TaskAdminPage() {
  const [tasks, setTasks] = useState<TaskRecord[]>([]);
  const [total, setTotal] = useState(0);
  const [status, setStatus] = useState("");
  const [type, setType] = useState("");
  const [limit, setLimit] = useState(20);
  const [offset, setOffset] = useState(0);
  const [selectedTask, setSelectedTask] = useState<TaskRecord | null>(null);
  const [backupRun, setBackupRun] = useState<BackupRunRecord | null>(null);
  const [backupRunError, setBackupRunError] = useState("");
  const [loading, setLoading] = useState(true);
  const [detailLoading, setDetailLoading] = useState(false);
  const [busyTask, setBusyTask] = useState("");
  const [error, setError] = useState("");
  const [message, setMessage] = useState("");
  const [lastRefreshedAt, setLastRefreshedAt] = useState("");

  const listReqSeq = useRef(0);
  const detailReqSeq = useRef(0);
  const selectedTaskRef = useRef<TaskRecord | null>(null);
  const modalRef = useRef<HTMLDivElement | null>(null);
  const triggerRef = useRef<HTMLElement | null>(null);

  selectedTaskRef.current = selectedTask;

  const loadTasks = useCallback(async (silent = false) => {
    const seq = ++listReqSeq.current;
    if (!silent) setLoading(true);
    try {
      const params = new URLSearchParams({ limit: String(limit), offset: String(offset) });
      if (status) params.set("status", status);
      if (type) params.set("type", type);
      const result = await apiFetch<{ items: TaskRecord[]; total: number }>(`/api/v1/tasks?${params.toString()}`);
      if (seq !== listReqSeq.current) return;
      setTasks(result.items);
      setTotal(result.total);
      setError("");
      setLastRefreshedAt(new Date().toLocaleTimeString("zh-CN", { hour12: false }));
    } catch (requestError) {
      if (seq !== listReqSeq.current) return;
      if (!silent) {
        setError(requestError instanceof Error ? requestError.message : "读取任务失败");
      }
    } finally {
      if (seq === listReqSeq.current && !silent) {
        setLoading(false);
      }
    }
  }, [status, type, limit, offset]);

  const fetchTaskDetail = useCallback(async (taskID: string, silent = false) => {
    const seq = ++detailReqSeq.current;
    if (!silent) {
      setDetailLoading(true);
      setError("");
      setBackupRun(null);
      setBackupRunError("");
    }
    try {
      const task = await apiFetch<TaskRecord>(`/api/v1/tasks/${encodeURIComponent(taskID)}`);
      if (seq !== detailReqSeq.current) return;
      setSelectedTask(task);
      if (task.type === "backup") {
        try {
          const run = await apiFetch<BackupRunRecord>(`/api/v1/backup/runs/${encodeURIComponent(taskID)}`);
          if (seq === detailReqSeq.current) setBackupRun(run);
        } catch (requestError) {
          if (seq === detailReqSeq.current) {
            setBackupRunError(requestError instanceof Error ? requestError.message : "读取备份目标结果失败");
          }
        }
      }
    } catch (requestError) {
      if (seq !== detailReqSeq.current) return;
      if (!silent) {
        setError(requestError instanceof Error ? requestError.message : "读取任务详情失败");
      }
    } finally {
      if (seq === detailReqSeq.current && !silent) {
        setDetailLoading(false);
      }
    }
  }, []);

  useEffect(() => {
    void loadTasks(false);
    const timer = window.setInterval(() => {
      void loadTasks(true);
      const current = selectedTaskRef.current;
      if (current && (current.status === "queued" || current.status === "running")) {
        void fetchTaskDetail(current.id, true);
      }
    }, 5000);
    return () => window.clearInterval(timer);
  }, [loadTasks, fetchTaskDetail]);

  const closeModal = useCallback(() => {
    detailReqSeq.current++;
    setSelectedTask(null);
    setBackupRun(null);
    setBackupRunError("");
    setDetailLoading(false);
    const previous = triggerRef.current;
    triggerRef.current = null;
    if (previous) {
      window.requestAnimationFrame(() => previous.focus());
    }
  }, []);

  useEffect(() => {
    if (!selectedTask) return;
    const prevOverflow = document.body.style.overflow;
    document.body.style.overflow = "hidden";
    window.requestAnimationFrame(() => {
      modalRef.current?.focus();
    });
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.key === "Escape") {
        event.preventDefault();
        closeModal();
      }
    };
    window.addEventListener("keydown", onKeyDown);
    return () => {
      document.body.style.overflow = prevOverflow;
      window.removeEventListener("keydown", onKeyDown);
    };
  }, [selectedTask, closeModal]);

  async function openTask(task: TaskRecord, trigger?: HTMLElement | null) {
    if (trigger) triggerRef.current = trigger;
    setSelectedTask(task);
    await fetchTaskDetail(task.id, false);
  }

  async function cancelTask(taskID: string) {
    setBusyTask(taskID);
    setMessage("");
    try {
      const updated = await apiFetch<TaskRecord>(`/api/v1/tasks/${encodeURIComponent(taskID)}/cancel`, { method: "POST" });
      setMessage("任务已取消。");
      if (selectedTaskRef.current?.id === taskID) {
        setSelectedTask(updated);
      }
      await loadTasks(true);
    } catch (requestError) {
      setError(requestError instanceof Error ? requestError.message : "取消任务失败");
    } finally {
      setBusyTask("");
    }
  }

  async function retryTask(taskID: string) {
    setBusyTask(taskID);
    setMessage("");
    setError("");
    try {
      const task = await apiFetch<TaskRecord>(`/api/v1/tasks/${encodeURIComponent(taskID)}/retry`, { method: "POST" });
      if (selectedTaskRef.current?.id === taskID) {
        setSelectedTask(task);
        setBackupRun(null);
        setBackupRunError("");
      }
      setMessage("任务已重新排队，正在等待后台执行。");
      await loadTasks(true);
    } catch (requestError) {
      setError(requestError instanceof Error ? requestError.message : "重试任务失败");
    } finally {
      setBusyTask("");
    }
  }

  function resetFilters(event: FormEvent) {
    event.preventDefault();
    setStatus("");
    setType("");
    setOffset(0);
  }

  const page = Math.floor(offset / limit) + 1;
  const pages = Math.max(1, Math.ceil(total / limit));
  const hasFilters = Boolean(status || type);

  return (
    <section className="content-card task-admin-page">
      <div className="relation-page-heading">
        <div>
          <p className="eyebrow">后台任务</p>
          <h1>同步任务中心</h1>
          <p className="muted">
            任务状态会在后台静默自动更新{lastRefreshedAt ? `（最近同步 ${lastRefreshedAt}）` : ""}；点击任务可弹出详情窗口查看执行记录或重新排队。
          </p>
        </div>
        <div className="table-actions">
          <button type="button" className="ghost-button" onClick={() => void loadTasks(true)}>立即刷新</button>
          <Link to="/manage" className="ghost-button">返回概览</Link>
        </div>
      </div>

      <form className="admin-filter-bar" onSubmit={resetFilters}>
        <label>
          任务状态
          <select value={status} onChange={(event) => { setStatus(event.target.value); setOffset(0); }}>
            {taskStatusFilterOptions.map((option) => (
              <option key={option.value || "all"} value={option.value}>{option.label}</option>
            ))}
          </select>
        </label>
        <label>
          任务类型
          <select value={type} onChange={(event) => { setType(event.target.value); setOffset(0); }}>
            {taskTypeFilterOptions.map((option) => (
              <option key={option.value || "all"} value={option.value}>{option.label}</option>
            ))}
          </select>
        </label>
        <label>
          每页条数
          <select value={limit} onChange={(event) => { setLimit(Number(event.target.value)); setOffset(0); }}>
            <option value={20}>20 条</option>
            <option value={50}>50 条</option>
            <option value={100}>100 条</option>
          </select>
        </label>
        {hasFilters && (
          <button type="submit" className="ghost-button compact-button">清空筛选</button>
        )}
      </form>

      {error && <p className="form-error" role="alert">{error}</p>}
      {message && <p className="form-success" role="status">{message}</p>}

      {loading ? (
        <p className="muted">正在读取任务列表…</p>
      ) : tasks.length === 0 ? (
        <div className="empty-card">
          <h3>暂无匹配任务</h3>
          <p className="muted">{hasFilters ? "请调整或清空筛选条件后重试。" : "当前没有后台任务，可从模块榜单或作品详情页发起同步。"}</p>
        </div>
      ) : (
        <>
          <div className="table-wrap">
            <table className="task-table">
              <thead>
                <tr>
                  <th>任务内容</th>
                  <th>状态</th>
                  <th>进度</th>
                  <th>重试次数</th>
                  <th>失败原因</th>
                  <th>更新时间</th>
                  <th>操作</th>
                </tr>
              </thead>
              <tbody>
                {tasks.map((task) => {
                  const typeLabel = formatTaskTypeLabel(task.type);
                  const errTypeLabel = formatTaskErrorCode(task.errorCode);
                  return (
                    <tr key={task.id}>
                      <td>
                        <button
                          type="button"
                          className="table-link"
                          onClick={(event) => void openTask(task, event.currentTarget)}
                        >
                          <strong>{typeLabel}</strong>
                          <small>{task.summary || `编号：${task.id}`}</small>
                        </button>
                      </td>
                      <td>
                        <span className={`task-status task-status-${task.status}`}>
                          {taskStatusLabels[task.status] ?? "未知状态"}
                        </span>
                      </td>
                      <td>
                        <div className="task-progress"><span style={{ width: `${task.progress}%` }} /></div>
                        <small>{task.progress}%</small>
                      </td>
                      <td>{task.retryCount} / {task.maxRetries} 次</td>
                      <td>
                        {task.errorMessage ? (
                          <span className="task-error-cell">
                            {errTypeLabel ? `${errTypeLabel}：` : ""}{task.errorMessage}
                          </span>
                        ) : (
                          <span className="muted">—</span>
                        )}
                      </td>
                      <td>{formatTime(task.updatedAt)}</td>
                      <td>
                        <div className="table-actions">
                          <button
                            type="button"
                            className="ghost-button compact-button"
                            onClick={(event) => void openTask(task, event.currentTarget)}
                          >
                            详情
                          </button>
                          {task.canCancel && (
                            <button
                              type="button"
                              className="ghost-button compact-button"
                              disabled={busyTask === task.id}
                              onClick={() => void cancelTask(task.id)}
                            >
                              {busyTask === task.id ? "取消中…" : "取消"}
                            </button>
                          )}
                          {task.canRetry && (
                            <button
                              type="button"
                              className="ghost-button compact-button"
                              disabled={busyTask === task.id}
                              onClick={() => void retryTask(task.id)}
                            >
                              {busyTask === task.id ? "提交中…" : "重试"}
                            </button>
                          )}
                        </div>
                      </td>
                    </tr>
                  );
                })}
              </tbody>
            </table>
          </div>
          <div className="pagination-bar">
            <span className="muted">共 {total} 条 · 第 {page}/{pages} 页</span>
            <div className="table-actions">
              <button
                type="button"
                className="ghost-button compact-button"
                disabled={offset === 0}
                onClick={() => setOffset(Math.max(0, offset - limit))}
              >
                上一页
              </button>
              <button
                type="button"
                className="ghost-button compact-button"
                disabled={offset + limit >= total}
                onClick={() => setOffset(offset + limit)}
              >
                下一页
              </button>
            </div>
          </div>
        </>
      )}

      {selectedTask && (
        <div
          className="task-modal-overlay"
          role="presentation"
          onClick={(event) => {
            if (event.target === event.currentTarget) closeModal();
          }}
        >
          <div
            ref={modalRef}
            className="task-modal"
            role="dialog"
            aria-modal="true"
            aria-labelledby="task-modal-title"
            tabIndex={-1}
          >
            <header className="task-modal-header">
              <div>
                <p className="eyebrow">任务详情</p>
                <h2 id="task-modal-title">{formatTaskTypeLabel(selectedTask.type)}</h2>
                <p className="muted">
                  {selectedTask.summary ? `${selectedTask.summary} · ` : ""}
                  {taskStatusLabels[selectedTask.status] ?? "未知状态"}
                </p>
              </div>
              <button type="button" className="ghost-button compact-button" onClick={closeModal}>
                关闭
              </button>
            </header>

            <div className="task-modal-body">
              <dl className="task-modal-facts">
                <div>
                  <dt>当前状态</dt>
                  <dd>
                    <span className={`task-status task-status-${selectedTask.status}`}>
                      {taskStatusLabels[selectedTask.status] ?? "未知状态"}
                    </span>
                  </dd>
                </div>
                <div>
                  <dt>执行进度</dt>
                  <dd>{selectedTask.progress}%</dd>
                </div>
                <div>
                  <dt>重试次数</dt>
                  <dd>{selectedTask.retryCount} / {selectedTask.maxRetries} 次</dd>
                </div>
                <div>
                  <dt>创建时间</dt>
                  <dd>{formatTime(selectedTask.createdAt)}</dd>
                </div>
                <div>
                  <dt>开始时间</dt>
                  <dd>{formatTime(selectedTask.startedAt)}</dd>
                </div>
                <div>
                  <dt>结束时间</dt>
                  <dd>{formatTime(selectedTask.finishedAt)}</dd>
                </div>
              </dl>

              {selectedTask.errorMessage && (
                <div className="task-modal-error" role="alert">
                  <strong>失败原因{selectedTask.errorCode ? `（${formatTaskErrorCode(selectedTask.errorCode)}）` : ""}</strong>
                  <p>{selectedTask.errorMessage}</p>
                </div>
              )}

              {detailLoading ? (
                <p className="muted">正在读取执行记录…</p>
              ) : (
                <>
                  {selectedTask.type === "backup" && (
                    <section className="task-modal-section">
                      <div className="home-module-heading">
                        <div>
                          <p className="eyebrow">备份目标结果</p>
                          <h3>{backupRun?.artifactName || "备份归档文件"}</h3>
                        </div>
                        <span className={`task-status task-status-${backupRun?.taskStatus || selectedTask.status}`}>
                          {taskStatusLabels[backupRun?.taskStatus || selectedTask.status] ?? "未知状态"}
                        </span>
                      </div>
                      {backupRunError && <p className="form-error" role="alert">{backupRunError}</p>}
                      {backupRun && (
                        <>
                          <p className="muted">
                            归档大小：{formatBytes(backupRun.artifactSize)} · 文件校验码：{backupRun.artifactSha256 || "计算中"}
                            {backupRun.includeUserState ? " · 包含用户观看记录" : ""}
                            {backupRun.includeEncryptedConfig ? " · 包含加密备份配置" : ""}
                          </p>
                          <div className="table-wrap">
                            <table className="management-table">
                              <thead>
                                <tr>
                                  <th>目标名称</th>
                                  <th>目标类型</th>
                                  <th>状态</th>
                                  <th>保存路径</th>
                                  <th>写入大小</th>
                                  <th>执行结果</th>
                                </tr>
                              </thead>
                              <tbody>
                                {backupRun.targets.map((target) => (
                                  <tr key={target.targetId}>
                                    <td>{target.displayName}</td>
                                    <td>{formatBackupTargetType(target.targetType)}</td>
                                    <td>
                                      <span className={`task-status task-status-${target.status}`}>
                                        {taskStatusLabels[target.status] ?? "未知状态"}
                                      </span>
                                    </td>
                                    <td><code>{target.artifactPath || "—"}</code></td>
                                    <td>{formatBytes(target.bytesWritten)}</td>
                                    <td>
                                      {target.errorMessage ? (
                                        <span className="form-error">{target.errorMessage}</span>
                                      ) : target.checksum ? (
                                        <small>校验码 {target.checksum.slice(0, 16)}…</small>
                                      ) : (
                                        <span className="muted">—</span>
                                      )}
                                    </td>
                                  </tr>
                                ))}
                              </tbody>
                            </table>
                          </div>
                        </>
                      )}
                    </section>
                  )}

                  <section className="task-modal-section">
                    <h3>执行记录</h3>
                    <div className="attempt-list">
                      {selectedTask.attempts?.length ? (
                        selectedTask.attempts.map((attempt) => (
                          <article className="attempt-card" key={attempt.id}>
                            <div>
                              <strong>第 {attempt.attemptNumber} 次执行</strong>
                              <small>
                                {taskStatusLabels[attempt.status] ?? "未知状态"} · 开始于 {formatTime(attempt.startedAt)}
                                {attempt.finishedAt ? ` · 结束于 ${formatTime(attempt.finishedAt)}` : ""}
                              </small>
                            </div>
                            <span className="attempt-code-badge">
                              {attempt.errorCode ? formatTaskErrorCode(attempt.errorCode) : "正常"}
                            </span>
                            {attempt.errorMessage && <p className="muted">{attempt.errorMessage}</p>}
                          </article>
                        ))
                      ) : (
                        <p className="muted">暂无执行记录</p>
                      )}
                    </div>
                  </section>

                  <p className="task-modal-id muted">任务编号：{selectedTask.id}</p>
                </>
              )}
            </div>

            <footer className="task-modal-footer">
              {selectedTask.canCancel && (
                <button
                  type="button"
                  className="ghost-button"
                  disabled={busyTask === selectedTask.id}
                  onClick={() => void cancelTask(selectedTask.id)}
                >
                  {busyTask === selectedTask.id ? "取消中…" : "取消任务"}
                </button>
              )}
              {selectedTask.canRetry && (
                <button
                  type="button"
                  className="primary-button"
                  disabled={busyTask === selectedTask.id}
                  onClick={() => void retryTask(selectedTask.id)}
                >
                  {busyTask === selectedTask.id ? "提交中…" : "重新排队"}
                </button>
              )}
              <button type="button" className="ghost-button" onClick={closeModal}>
                关闭窗口
              </button>
            </footer>
          </div>
        </div>
      )}
    </section>
  );
}
