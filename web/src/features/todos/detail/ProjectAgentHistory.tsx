import { useState } from "react";
import { currentLanguage, t } from "../../../i18n";
import type { ProjectRecorder } from "../../../lib/todos";
import { DetailAuditDisclosure } from "./TodoDetailAudit";

export function ProjectAgentHistory({ record, closed }: { record?: ProjectRecorder; closed: boolean }) {
  const [expanded, setExpanded] = useState(false);
  const notes = record?.notes ?? [];
  const state = record ? t(`todos.project_state_${record.state}`) : t("todos.recorder_first_read");
  const time = (value: string) => <time dateTime={value}>{new Date(value).toLocaleString(currentLanguage())}</time>;
  return (
    <div className="col-span-full mt-2 min-w-0 space-y-1.5 text-label text-ink-2">
      {record?.reply_text && (
        <details className="rounded-control border border-line px-3 py-2">
          <summary className="cursor-pointer font-medium">{t("todos.worker_result")}</summary>
          <p className="mt-2 max-h-72 overflow-auto whitespace-pre-wrap break-words">{record.reply_text}</p>
        </details>
      )}
      <DetailAuditDisclosure
        testId="project-agent-history"
        toggleTestId="project-agent-history-toggle"
        title={t(closed ? "todos.project_recorders" : "todos.recorder_progress")}
        summary={closed ? undefined : state}
        expanded={expanded}
        onToggle={() => setExpanded(!expanded)}
      >
        <div className="mb-2 space-y-1">
          <p>{record?.cursor ? t("todos.recorder_cursor", { n: record.cursor }) : t("todos.recorder_first_read")}</p>
          {record?.reply_seq && <p>{t("todos.recorder_final_seq", { n: record.reply_seq })}</p>}
          {record?.last_attempt_at && <p>{t("todos.recorder_attempt")} · {time(record.last_attempt_at)}</p>}
          {!closed && record?.waiting_for_model && (
            <p>
              {record.retry_at ? t(`todos.recorder_${record.failure_kind ?? "failed"}`) : record.last_attempt_at ? t("todos.recorder_retrying") : t("todos.project_model_wait")}
              {!!record.failures && <> · {t("todos.recorder_failures", { n: record.failures })}</>}
            </p>
          )}
          {!closed && record?.retry_at && <p>{t("todos.recorder_retry")} · {time(record.retry_at)}</p>}
        </div>
        <ol className="space-y-2">
          {notes.map((note, index) => (
            <li key={`${note.seq}-${index}`} className="break-words">
              <div className="text-submeta text-ink-3">
                <time dateTime={note.at}>{new Date(note.at).toLocaleString(currentLanguage())}</time>
                {" · "}{t(`todos.project_note_${note.kind}`)}
              </div>
              {note.text}
            </li>
          ))}
        </ol>
        {closed && record?.next && (
          <p className="mt-2 break-words">
            <strong>{t("todos.project_past_next")}</strong>
            {record.next_at && <> · <time dateTime={record.next_at}>{new Date(record.next_at).toLocaleString(currentLanguage())}</time></>}
            {" · "}{record.next}
          </p>
        )}
      </DetailAuditDisclosure>
      {!closed && record?.next && <p className="break-words"><strong>{t("todos.project_next")}</strong> · {record.next}</p>}
    </div>
  );
}
