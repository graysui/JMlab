import { useEffect, useState } from "react";
import { Link } from "react-router-dom";
import { apiFetch } from "../lib/api";

export type RankingDefinition = { id: string; name: string; periods: Array<{ value: string; label: string }> };
type Target = { rankingType: string; period: string };
type Schedule = { enabled: boolean; intervalHours: number; updateTime: string; targets: Target[]; lastRunAt?: string };

function sameTarget(a: Target, b: Target): boolean {
  return a.rankingType === b.rankingType && a.period === b.period;
}

export function ModuleRankingsPanel({ moduleId, enabled }: { moduleId: string; enabled: boolean }) {
  const path = `/api/v1/admin/modules/${encodeURIComponent(moduleId)}/rankings`;
  const [definitions, setDefinitions] = useState<RankingDefinition[]>([]);
  const [revision, setRevision] = useState("");
  const [schedule, setSchedule] = useState<Schedule>({ enabled: false, intervalHours: 24, updateTime: "", targets: [] });
  const [selectedTargets, setSelectedTargets] = useState<Target[]>([]);
  const [busy, setBusy] = useState(false);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState("");
  const [message, setMessage] = useState("");
  const [taskId, setTaskId] = useState("");

  const allTargets: Target[] = definitions.flatMap((d) =>
    d.periods.map((p) => ({ rankingType: d.id, period: p.value })),
  );

  async function load() {
    const result = await apiFetch<{ items: RankingDefinition[]; revision: string; schedule: Schedule }>(path);
    setDefinitions(result.items);
    setRevision(result.revision);
    setSchedule({ ...result.schedule, updateTime: result.schedule.updateTime || "" });
    const validTargets = result.items.flatMap((d) =>
      d.periods.map((p) => ({ rankingType: d.id, period: p.value })),
    );
    setSelectedTargets((current) => {
      const kept = current.filter((item) => validTargets.some((valid) => sameTarget(valid, item)));
      if (kept.length > 0) return kept;
      return validTargets.length > 0 ? [validTargets[0]] : [];
    });
  }

  useEffect(() => {
    void load()
      .catch((e) => setError(String(e.message || e)))
      .finally(() => setLoading(false));
  }, [moduleId]);

  function toggleTarget(target: Target, checked: boolean) {
    setSelectedTargets((current) =>
      checked
        ? current.some((item) => sameTarget(item, target))
          ? current
          : [...current, target]
        : current.filter((item) => !sameTarget(item, target)),
    );
  }

  async function executeSync() {
    const orderedTargets = allTargets.filter((target) => selectedTargets.some((item) => sameTarget(item, target)));
    if (orderedTargets.length === 0) return;
    setBusy(true);
    setError("");
    setMessage("");
    setTaskId("");
    const queuedTaskIds: string[] = [];
    const failedMessages: string[] = [];

    for (const target of orderedTargets) {
      const def = definitions.find((d) => d.id === target.rankingType);
      const periodLabel = def?.periods.find((p) => p.value === target.period)?.label || target.period;
      const displayName = `${def?.name || target.rankingType}（${periodLabel}）`;
      try {
        const result = await apiFetch<{ taskId: string }>(path, {
          method: "POST",
          body: JSON.stringify({ revision, rankingType: target.rankingType, period: target.period }),
        });
        queuedTaskIds.push(result.taskId);
      } catch (e) {
        const reason = e instanceof Error ? e.message : "操作失败";
        failedMessages.push(`${displayName}：${reason}`);
      }
    }

    if (queuedTaskIds.length > 0) {
      setTaskId(queuedTaskIds.length === 1 ? queuedTaskIds[0] : "");
      if (queuedTaskIds.length === 1 && failedMessages.length === 0) {
        setMessage("任务已加入队列，完成后榜单会显示已入库内容。");
      } else {
        setMessage(`${queuedTaskIds.length} 个榜单同步任务已加入队列，完成后榜单会显示已入库内容。`);
      }
    }
    if (failedMessages.length > 0) {
      setError(`以下榜单未能提交：${failedMessages.join("；")}`);
    }
    setBusy(false);
  }

  async function saveSchedule() {
    setBusy(true);
    setError("");
    setMessage("");
    try {
      const result = await apiFetch<Schedule>(`${path}/schedule`, {
        method: "PUT",
        body: JSON.stringify(schedule),
      });
      setSchedule(result);
      setMessage("自动更新计划已保存。停用模块时不会执行。");
    } catch (e) {
      setError(e instanceof Error ? e.message : "保存自动更新失败");
    } finally {
      setBusy(false);
    }
  }

  if (loading) return <p role="status">正在读取榜单设置…</p>;

  return (
    <section className="dashboard-panel">
      <h2>榜单与自动更新</h2>
      <p className="muted">榜单和范围由模块提供，支持勾选多个榜单批量提交到后台队列保存。新计划默认关闭。</p>
      {error && (
        <p className="form-error" role="alert">
          {error}{" "}
          <button
            type="button"
            className="ghost-button compact-button"
            onClick={() => void load().then(() => setError("")).catch((e) => setError(e.message))}
          >
            刷新设置
          </button>
        </p>
      )}
      {message && (
        <p className="form-success" role="status">
          {message}
        </p>
      )}
      {message && (
        <div className="table-actions">
          <Link to={taskId ? `/manage/tasks?taskId=${encodeURIComponent(taskId)}` : "/manage/tasks"} className="ghost-button compact-button">
            {taskId ? "查看任务进度" : "查看全部任务进度"}
          </Link>
        </div>
      )}

      <form
        className="module-config-form"
        onSubmit={(e) => {
          e.preventDefault();
          void executeSync();
        }}
      >
        <fieldset disabled={busy || !enabled} aria-label="立即同步榜单">
          <div className="ranking-sync-header">
            <div>
              <h3>立即同步榜单</h3>
              <p className="muted">已选 {selectedTargets.length} / {allTargets.length} 项</p>
            </div>
            <div className="table-actions">
              <button
                type="button"
                className="ghost-button compact-button"
                disabled={allTargets.length === 0 || selectedTargets.length === allTargets.length}
                onClick={() => setSelectedTargets(allTargets)}
              >
                全选
              </button>
              <button
                type="button"
                className="ghost-button compact-button"
                disabled={selectedTargets.length === 0}
                onClick={() => setSelectedTargets([])}
              >
                清空选择
              </button>
            </div>
          </div>

          <div className="ranking-sync-grid">
            {definitions.map((d) => (
              <fieldset className="ranking-sync-group" key={d.id}>
                <legend>{d.name}</legend>
                <div className="ranking-sync-periods">
                  {d.periods.map((p) => {
                    const target = { rankingType: d.id, period: p.value };
                    const checked = selectedTargets.some((t) => sameTarget(t, target));
                    return (
                      <label className="inline-check" key={p.value}>
                        <input
                          type="checkbox"
                          checked={checked}
                          onChange={(e) => toggleTarget(target, e.target.checked)}
                        />
                        {p.label}
                      </label>
                    );
                  })}
                </div>
              </fieldset>
            ))}
          </div>

          <button className="primary-button" disabled={selectedTargets.length === 0}>
            {busy ? "正在提交同步任务…" : selectedTargets.length > 1 ? `立即同步所选榜单（${selectedTargets.length} 项）` : "立即同步所选榜单"}
          </button>
        </fieldset>
      </form>

      <form
        className="module-config-form"
        onSubmit={(e) => {
          e.preventDefault();
          void saveSchedule();
        }}
      >
        <h3>自动更新</h3>
        <fieldset disabled={busy} aria-label="自动更新设置">
          <label className="inline-check">
            <input
              type="checkbox"
              checked={schedule.enabled}
              onChange={(e) => setSchedule({ ...schedule, enabled: e.target.checked })}
            />
            开启自动更新
          </label>
          <label>
            执行方式
            <select
              value={schedule.updateTime ? "daily" : "interval"}
              onChange={(e) => setSchedule({ ...schedule, updateTime: e.target.value === "daily" ? "04:00" : "" })}
            >
              <option value="interval">按时间间隔</option>
              <option value="daily">每天固定时间</option>
            </select>
          </label>
          {schedule.updateTime ? (
            <label>
              每天执行时间（服务器时区）
              <input
                type="time"
                required
                value={schedule.updateTime}
                onChange={(e) => setSchedule({ ...schedule, updateTime: e.target.value })}
              />
            </label>
          ) : (
            <label>
              间隔小时
              <input
                type="number"
                min={1}
                max={720}
                required
                value={schedule.intervalHours}
                onChange={(e) => setSchedule({ ...schedule, intervalHours: Number(e.target.value) })}
              />
            </label>
          )}
          <div className="ranking-sync-header">
            <h4>需要更新的榜单范围</h4>
            <div className="table-actions">
              <button
                type="button"
                className="ghost-button compact-button"
                disabled={allTargets.length === 0 || schedule.targets.length === allTargets.length}
                onClick={() => setSchedule({ ...schedule, targets: allTargets })}
              >
                全选
              </button>
              <button
                type="button"
                className="ghost-button compact-button"
                disabled={schedule.targets.length === 0}
                onClick={() => setSchedule({ ...schedule, targets: [] })}
              >
                清空
              </button>
            </div>
          </div>
          <div className="ranking-sync-grid">
            {definitions.map((d) => (
              <fieldset className="ranking-sync-group" key={d.id}>
                <legend>{d.name}</legend>
                <div className="ranking-sync-periods">
                  {d.periods.map((p) => {
                    const checked = schedule.targets.some((t) => t.rankingType === d.id && t.period === p.value);
                    return (
                      <label className="inline-check" key={p.value}>
                        <input
                          type="checkbox"
                          checked={checked}
                          onChange={(e) =>
                            setSchedule({
                              ...schedule,
                              targets: e.target.checked
                                ? [...schedule.targets, { rankingType: d.id, period: p.value }]
                                : schedule.targets.filter((t) => !(t.rankingType === d.id && t.period === p.value)),
                            })
                          }
                        />
                        {p.label}
                      </label>
                    );
                  })}
                </div>
              </fieldset>
            ))}
          </div>
          {schedule.lastRunAt && <p className="muted">上次提交：{new Date(schedule.lastRunAt).toLocaleString()}</p>}
          <button className="primary-button">保存自动更新</button>
        </fieldset>
      </form>
    </section>
  );
}
