import { useEffect, useMemo, useState } from "react";
import { t } from "../i18n";
import { api, enc, errorText, isAbort } from "../lib/api";
import { useScope, useScopedTodos } from "../lib/current-assistant";
import { projectInfo, type KBEntry, type KBList } from "../lib/kb";
import { sameManager, stampedHeaders } from "../lib/manager-choice";
import { navigate } from "../lib/router";
import { onHubEvent, refreshTodos, useStore } from "../lib/store";
import { todoStatus, todoStatusLabel, type Todo } from "../lib/todos";
import { loadOlderClosed } from "../features/todos/closed-history";
import { Button, Dialog, IconButton, Loading } from "../ui/atoms";
import { Icon } from "../ui/icons";

type Action = { kind: "create" | "task" } | { kind: "merge"; source: KBEntry };
const field = "w-full rounded-control border border-line bg-canvas px-3 py-2 text-sm";
const row =
  "flex w-full items-center gap-3 border-b border-line px-3 py-3 text-left last:border-0 hover:bg-hover";

function taskState(todo: Todo): string {
  if (todo.project_status) return t(`todos.project_state_${todo.project_status}`);
  return todoStatusLabel(todo, todoStatus(todo));
}

export function Projects({ id, onToggleSidebar }: { id?: string; onToggleSidebar: () => void }) {
  const scope = useScope();
  const todos = useScopedTodos();
  const todosReady = useStore((s) => s.todosLoaded);
  const todosError = useStore((s) => s.todosError);
  const more = useStore((s) =>
    Object.entries(s.closedCursors).some(([m, c]) => c.has_more && sameManager(m, scope.id)),
  );
  const [entries, setEntries] = useState<KBEntry[]>();
  const [error, setError] = useState("");
  const [revision, setRevision] = useState(0);
  const [suggestions, setSuggestions] = useState(false);
  const [action, setAction] = useState<Action>();
  const [name, setName] = useState("");
  const [notes, setNotes] = useState("");
  const [target, setTarget] = useState("");
  const [busy, setBusy] = useState(false);

  useEffect(() => {
    void refreshTodos();
    const refresh = () => setRevision((v) => v + 1);
    const changed = onHubEvent("kb.changed", refresh);
    const connected = onHubEvent("hello", refresh);
    window.addEventListener("focus", refresh);
    return () => {
      changed();
      connected();
      window.removeEventListener("focus", refresh);
    };
  }, [scope.id]);

  useEffect(() => {
    const ac = new AbortController();
    api<KBList>("/kb/projects", { signal: ac.signal, headers: stampedHeaders(scope.id) })
      .then((answer) => {
        setEntries((answer.items ?? []).filter((e) => projectInfo(e)?.status !== "ignored"));
        setError("");
      })
      .catch((e) => {
        if (!isAbort(e)) setError(errorText(e));
      });
    return () => ac.abort();
  }, [revision, scope.id]);

  const managed = entries?.filter((p) => p.owner_managed) ?? [];
  const proposed = entries?.filter((p) => !p.owner_managed) ?? [];
  const selected = entries?.find((p) => p.id === id);
  const grouped = useMemo(() => {
    const canonical = new Map<string, string>();
    for (const e of entries ?? []) for (const old of e.merged_project_ids ?? []) canonical.set(old, e.id);
    const byProject = new Map<string, Todo[]>();
    for (const todo of todos) {
      if (!todo.project) continue;
      const key = canonical.get(todo.project) ?? todo.project;
      const group = byProject.get(key) ?? [];
      group.push(todo);
      byProject.set(key, group);
    }
    return byProject;
  }, [entries, todos]);
  const tasks = id ? (grouped.get(id) ?? []) : [];

  function show(a: Action) {
    setName("");
    setNotes("");
    setTarget("");
    setError("");
    setAction(a);
  }
  async function save(confirm?: KBEntry) {
    if (busy) return;
    setBusy(true);
    setError("");
    const headers = stampedHeaders(scope.id);
    try {
      if (confirm) {
        await api(`/kb/projects/${enc(confirm.id)}`, {
          method: "PUT",
          headers,
          json: { manage_project: true },
        });
        setEntries((list) => list?.map((p) => (p.id === confirm.id ? { ...p, owner_managed: true } : p)));
      } else if (action?.kind === "create") {
        const title = name.trim();
        if (!title) return;
        const existing = entries?.find((p) => p.name === title || p.id === title);
        const result = await api<{ id: string }>(`/kb/projects/${enc(existing?.id ?? title)}`, {
          method: "PUT",
          headers,
          json: existing ? { manage_project: true } : { name: title, manage_project: true },
        });
        navigate({ name: "projects", id: result.id });
      } else if (action?.kind === "merge" && target) {
        await api(`/kb/projects/${enc(action.source.id)}`, {
          method: "PUT",
          headers,
          json: { merge_into: target },
        });
      } else if (action?.kind === "task" && selected && name.trim()) {
        await api("/todos", {
          method: "POST",
          headers,
          json: { project: selected.id, project_workflow: true, title: name.trim(), notes: notes.trim() },
        });
        await refreshTodos({ invalidate: true });
      } else return;
      setAction(undefined);
      setRevision((v) => v + 1);
    } catch (e) {
      setError(errorText(e));
    } finally {
      setBusy(false);
    }
  }
  const section = "overflow-hidden rounded-card border border-line bg-surface";
  return (
    <div className="flex h-full min-w-0 flex-col bg-canvas text-ink">
      <header className="flex min-h-14 items-center gap-3 border-b border-line px-4">
        <IconButton
          icon="sidebar"
          label={t("knowledge-kblist.sidebar")}
          onClick={onToggleSidebar}
          className="lg:hidden"
        />
        {id && (
          <IconButton
            icon="chevronLeft"
            label={t("lib-kb.kind_projects")}
            onClick={() => navigate({ name: "projects" })}
          />
        )}
        <h1 className="min-w-0 flex-1 truncate text-lg font-semibold">
          {selected?.name || t("lib-kb.kind_projects")}
        </h1>
        {!id && <Button onClick={() => show({ kind: "create" })}>{t("todos.project_new")}</Button>}
        {selected && <Button onClick={() => show({ kind: "task" })}>{t("todos.project_new_todo")}</Button>}
      </header>
      <main className="min-h-0 flex-1 overflow-auto">
        <div className="mx-auto grid max-w-4xl gap-4 p-4 sm:p-6">
          {!action && (error || todosError) && (
            <p role="alert" className="text-danger">
              {error || todosError}{" "}
              <Button
                onClick={() => {
                  setRevision((v) => v + 1);
                  void refreshTodos();
                }}
              >
                {t("app.retry")}
              </Button>
            </p>
          )}
          {!entries && !error && <Loading />}
          {entries && !id && (
            <>
              <div className="flex items-center gap-2">
                <Button tone={!suggestions ? "accent" : undefined} onClick={() => setSuggestions(false)}>
                  {t("todos.project_mine")} · {managed.length}
                </Button>
                <Button tone={suggestions ? "accent" : undefined} onClick={() => setSuggestions(true)}>
                  {t("todos.project_suggestions")} · {proposed.length}
                </Button>
              </div>
              <div className={section}>
                {(suggestions ? proposed : managed).map((p) => {
                  const cards = grouped.get(p.id) ?? [];
                  const open = cards.filter((c) => !c.done_at);
                  const done = cards.length - open.length;
                  const waiting = open.filter(
                    (c) =>
                      c.project_status === "delivered" ||
                      c.project_status === "blocked" ||
                      c.project_status === "start_failed" ||
                      c.view?.section === "needs_you",
                  ).length;
                  const working = open.filter((c) =>
                    c.project_status ? (c.project_status === "working" || c.project_status === "summarizing") : c.view?.section === "working",
                  ).length;
                  return (
                    <div
                      key={p.id}
                      className="flex flex-wrap items-center gap-2 border-b border-line px-3 last:border-0"
                    >
                      <button
                        className="flex min-w-0 flex-1 items-center gap-3 py-3 text-left hover:text-accent"
                        onClick={() => navigate({ name: "projects", id: p.id })}
                      >
                        <Icon name="folder" size={18} />
                        <span className="min-w-0">
                          <strong className="block truncate">{p.name}</strong>
                          {todosReady && (
                            <span className="text-meta text-ink-2">
                              {t("todos.project_counts", {
                                total: open.length,
                                done: more ? t("todos.project_loaded_done", { n: done }) : done,
                                working,
                                waiting,
                              })}
                            </span>
                          )}
                        </span>
                      </button>
                      {suggestions && (
                        <>
                          <Button disabled={busy} onClick={() => void save(p)}>
                            {t("todos.project_confirm")}
                          </Button>
                          {managed.length > 0 && (
                            <Button disabled={busy} onClick={() => show({ kind: "merge", source: p })}>
                              {t("todos.project_match")}
                            </Button>
                          )}
                        </>
                      )}
                    </div>
                  );
                })}
                {!(suggestions ? proposed : managed).length && (
                  <p className="p-4 text-sm text-ink-2">
                    {t(suggestions ? "todos.project_no_suggestions" : "todos.project_no_managed")}
                  </p>
                )}
              </div>
            </>
          )}
          {entries && id && !selected && <p>{t("todos.project_missing")}</p>}
          {selected && (
            <>
              {selected.one_line && <p className="text-sm text-ink-2">{selected.one_line}</p>}
              <div className="flex flex-wrap gap-2">
                <Button onClick={() => navigate({ name: "kb", kind: "projects", id: selected.id })}>
                  {t("todos.project_notes")}
                </Button>
                {!selected.owner_managed && (
                  <Button disabled={busy} onClick={() => void save(selected)}>
                    {t("todos.project_confirm")}
                  </Button>
                )}
              </div>
              <h2 className="font-semibold">{t("sidebar.nav_todos")}</h2>
              <div className={section}>
                {!todosReady ? (
                  <Loading />
                ) : tasks.length === 0 ? (
                  <p className="p-4 text-sm text-ink-2">{t("todos.project_empty_tasks")}</p>
                ) : (
                  tasks.map((todo) => (
                    <button
                      key={todo.id}
                      className={row}
                      onClick={() => navigate({ name: "todos", id: todo.id, manager: todo.manager })}
                    >
                      <span className="min-w-0 flex-1 truncate">{todo.title}</span>
                      <span className="text-meta text-ink-2">{taskState(todo)}</span>
                      <Icon name="chevronRight" size={16} />
                    </button>
                  ))
                )}
              </div>
              {more && (
                <Button onClick={() => void loadOlderClosed(scope.id)}>{t("todos.project_history")}</Button>
              )}
            </>
          )}
        </div>
      </main>
      {action && (
        <Dialog
          open
          title={t(
            action.kind === "merge"
              ? "todos.project_match"
              : action.kind === "create"
                ? "todos.project_new"
                : "todos.project_new_todo",
          )}
          onClose={() => {
            if (!busy) setAction(undefined);
          }}
        >
          <form
            className="grid gap-3"
            onSubmit={(e) => {
              e.preventDefault();
              void save();
            }}
          >
            {action.kind === "merge" ? (
              <label>
                {action.source.name}
                <select className={field} required value={target} onChange={(e) => setTarget(e.target.value)}>
                  <option value="">{t("todos.project_choose")}</option>
                  {managed.map((p) => (
                    <option key={p.id} value={p.id}>
                      {p.name}
                    </option>
                  ))}
                </select>
              </label>
            ) : (
              <label>
                {t(action.kind === "create" ? "todos.project_name" : "todos.project_task_title")}
                <input
                  autoFocus
                  required
                  className={field}
                  value={name}
                  onChange={(e) => setName(e.target.value)}
                />
              </label>
            )}
            {action.kind === "task" && selected && !selected.owner_managed && (
              <p className="text-sm text-ink-2">{t("todos.project_selection_confirms")}</p>
            )}
            {action.kind === "task" && (
              <label>
                {t("todos.project_brief")}
                <textarea
                  className={field}
                  rows={4}
                  value={notes}
                  onChange={(e) => setNotes(e.target.value)}
                />
              </label>
            )}
            {error && (
              <p role="alert" className="text-danger">
                {error}
              </p>
            )}
            <button
              type="submit"
              disabled={busy || !(action.kind === "merge" ? target : name.trim())}
              className="justify-self-end rounded-control bg-accent px-4 py-2 text-white disabled:opacity-50"
            >
              {t(action.kind === "merge" ? "todos.project_merge" : "common.save")}
            </button>
          </form>
        </Dialog>
      )}
    </div>
  );
}
