import { useState } from "react";
import { apiFetch } from "../lib/api";
import { ModuleFieldInput, fieldInitial, fieldValue, visibleFields, type ModuleField } from "./ModuleFields";

export type ModuleAction = {
  id: string;
  name: string;
  description?: string;
  confirmation?: string;
  afterField?: string;
  fields?: Record<string, ModuleField>;
  columns?: Record<string, string>;
};

type ActionResult = {
  message?: string;
  values?: Record<string, unknown>;
  items?: Record<string, unknown>[];
};

export function ModuleActionsPanel({
  moduleId,
  revision,
  actions,
  enabled,
  onUpdated,
}: {
  moduleId: string;
  revision: string;
  actions: ModuleAction[];
  enabled: boolean;
  onUpdated: () => Promise<void>;
}) {
  const [inputs, setInputs] = useState<Record<string, Record<string, unknown>>>({});
  const [busyAction, setBusyAction] = useState("");
  const [confirmAction, setConfirmAction] = useState("");
  const [errors, setErrors] = useState<Record<string, string>>({});
  const [results, setResults] = useState<Record<string, ActionResult>>({});

  if (actions.length === 0) return null;

  const hasFieldActions = actions.some((item) => visibleFields(item.fields).length > 0);
  const display = (value: unknown) =>
    typeof value === "string" || typeof value === "number" || typeof value === "boolean"
      ? String(value)
      : value == null
        ? ""
        : JSON.stringify(value);

  async function run(action: ModuleAction) {
    const fields = visibleFields(action.fields);
    const values = inputs[action.id] ?? {};
    for (const [key, field] of fields) {
      const val = values[key] ?? fieldInitial(field);
      if (field.required && (val === "" || val === undefined || val === null)) {
        setErrors((current) => ({ ...current, [action.id]: `请填写${field.label || key}。` }));
        return;
      }
    }
    if (action.confirmation && confirmAction !== action.id) {
      setConfirmAction(action.id);
      return;
    }
    setBusyAction(action.id);
    setErrors((current) => ({ ...current, [action.id]: "" }));
    try {
      const payload = Object.fromEntries(
        fields.map(([key, field]) => [key, fieldValue(field, values[key] ?? fieldInitial(field))]),
      );
      const result = await apiFetch<ActionResult>(
        `/api/v1/admin/modules/${encodeURIComponent(moduleId)}/actions/${encodeURIComponent(action.id)}`,
        { method: "POST", body: JSON.stringify({ revision, input: payload }) },
      );
      setResults((current) => ({ ...current, [action.id]: result }));
      setInputs((current) => ({
        ...current,
        [action.id]: Object.fromEntries(
          fields.map(([key, field]) => [key, field.secret || field.type === "password" ? "" : (values[key] ?? fieldInitial(field))]),
        ),
      }));
      setConfirmAction("");
      await onUpdated();
    } catch (requestError) {
      setErrors((current) => ({
        ...current,
        [action.id]: requestError instanceof Error ? requestError.message : "模块操作失败",
      }));
    } finally {
      setBusyAction("");
    }
  }

  function chooseRow(row: Record<string, unknown>) {
    setInputs((current) => {
      const next = { ...current };
      for (const item of actions) {
        const nextValues = { ...(next[item.id] ?? {}) };
        for (const [key, field] of visibleFields(item.fields)) {
          if (row[key] !== undefined) nextValues[key] = fieldInitial(field, row[key]);
        }
        next[item.id] = nextValues;
      }
      return next;
    });
    setConfirmAction("");
  }

  return (
    <section className="dashboard-panel">
      <h2>模块功能</h2>
      <div className="module-action-list">
        {actions.map((action) => {
          const fields = visibleFields(action.fields);
          const values = inputs[action.id] ?? {};
          const result = results[action.id];
          const rows = Array.isArray(result?.items)
            ? result.items
            : result?.values
              ? [result.values]
              : [];
          const columns = Object.entries(action.columns ?? {});
          const error = errors[action.id];
          const isBusy = busyAction !== "";
          const confirming = confirmAction === action.id;

          return (
            <article className="module-action-card" key={action.id}>
              {fields.length > 0 ? (
                <form
                  className="module-config-form"
                  onSubmit={(event) => {
                    event.preventDefault();
                    void run(action);
                  }}
                >
                  <h3>{action.name}</h3>
                  {action.description && <p className="muted">{action.description}</p>}
                  <fieldset disabled={isBusy || !enabled}>
                    {fields.map(([key, field]) => (
                      <label key={key}>
                        {field.label || key}
                        <ModuleFieldInput
                          field={field}
                          required={field.required}
                          value={values[key] ?? fieldInitial(field)}
                          onChange={(value) =>
                            setInputs((current) => ({
                              ...current,
                              [action.id]: { ...values, [key]: value },
                            }))
                          }
                        />
                        {field.description && <small>{field.description}</small>}
                      </label>
                    ))}
                    {confirming && (
                      <p className="form-error" role="alert">
                        {action.confirmation} 推荐先核对上方信息，再确认执行。
                      </p>
                    )}
                    <div className="table-actions">
                      <button className="primary-button">
                        {busyAction === action.id ? "正在处理…" : confirming ? "确认执行" : action.name}
                      </button>
                      {confirming && (
                        <button type="button" className="ghost-button" onClick={() => setConfirmAction("")}>
                          取消
                        </button>
                      )}
                      <button
                        type="button"
                        className="ghost-button"
                        onClick={() => {
                          setInputs((current) => ({ ...current, [action.id]: {} }));
                          setConfirmAction("");
                        }}
                      >
                        清空填写
                      </button>
                    </div>
                  </fieldset>
                </form>
              ) : (
                <div className="module-action-row">
                  <div className="module-action-info">
                    <h3>{action.name}</h3>
                    {action.description && <p className="muted">{action.description}</p>}
                    {confirming && (
                      <p className="form-error" role="alert">
                        {action.confirmation}
                      </p>
                    )}
                  </div>
                  <div className="table-actions">
                    <button
                      type="button"
                      className="primary-button"
                      disabled={isBusy || !enabled}
                      onClick={() => void run(action)}
                    >
                      {busyAction === action.id ? "正在处理…" : confirming ? "确认执行" : action.name}
                    </button>
                    {confirming && (
                      <button type="button" className="ghost-button" disabled={isBusy} onClick={() => setConfirmAction("")}>
                        取消
                      </button>
                    )}
                  </div>
                </div>
              )}

              {error && <p className="form-error" role="alert">{error}</p>}
              {result?.message && <p className="form-success" role="status">{result.message}</p>}

              {rows.length > 0 && columns.length > 0 && (
                <div className="table-wrap">
                  <table className="management-table">
                    <thead>
                      <tr>
                        {columns.map(([key, label]) => (
                          <th key={key}>{label}</th>
                        ))}
                        {hasFieldActions && <th>填写操作</th>}
                      </tr>
                    </thead>
                    <tbody>
                      {rows.map((row, index) => (
                        <tr key={index}>
                          {columns.map(([key]) => (
                            <td key={key}>{display(row[key])}</td>
                          ))}
                          {hasFieldActions && (
                            <td>
                              <button type="button" className="ghost-button" disabled={isBusy} onClick={() => chooseRow(row)}>
                                选择此项
                              </button>
                            </td>
                          )}
                        </tr>
                      ))}
                    </tbody>
                  </table>
                  {hasFieldActions && <p className="muted">选择后，将在上方对应表单中预填所选内容。</p>}
                </div>
              )}
            </article>
          );
        })}
      </div>
    </section>
  );
}
