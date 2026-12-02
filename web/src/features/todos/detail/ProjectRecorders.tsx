import { t } from "../../../i18n";
import type { Todo } from "../../../lib/todos";

export function ProjectRecorders({ todo }: { todo: Todo }) {
  return (
    <section className="my-4 space-y-3" aria-label={t("todos.project_recorders")}>
      <h3 className="font-semibold">{t("todos.project_recorders")} · {t(`todos.project_state_${todo.project_status ?? "ready"}`)}</h3>
      {(todo.agents ?? []).filter((agent) => !agent.dismissed_at).map((agent) => {
        const record = todo.project_recorders?.find((entry) => entry.machine === agent.machine_id && entry.session === agent.session_id);
        return (
          <details key={JSON.stringify([agent.machine_id, agent.session_id])} className="rounded-control border border-line p-3">
            <summary className="cursor-pointer font-medium">{agent.title || agent.session_id} · {record ? t(`todos.project_state_${record.state}`) : t("todos.project_recording")}</summary>
            <p className="break-all text-submeta text-ink-3">{agent.machine_id} · {agent.cwd}</p>
            {record?.waiting_for_model && <p className="text-label text-ink-2">{t("todos.project_model_wait")}</p>}
            <ol className="my-2 space-y-2">
              {record?.notes?.map((note, index) => (
                <li key={`${note.seq}-${index}`} className="text-label">
                  <time dateTime={note.at} className="text-ink-3">{new Date(note.at).toLocaleString()}</time>
                  {" · "}{t(`todos.project_note_${note.kind}`)} · {note.text}
                </li>
              ))}
            </ol>
            {record?.next && <p className="text-label"><strong>{t("todos.project_next")}</strong> · {record.next}</p>}
          </details>
        );
      })}
    </section>
  );
}
