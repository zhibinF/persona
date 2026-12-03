import { useState } from "react";
import { currentLanguage, t } from "../../../i18n";
import type { ProjectRecorder } from "../../../lib/todos";
import { DetailAuditDisclosure } from "./TodoDetailAudit";

export function ProjectAgentHistory({ record, closed }: { record: ProjectRecorder; closed: boolean }) {
  const [expanded, setExpanded] = useState(false);
  const notes = record.notes ?? [];
  const state = t(`todos.project_state_${record.state}`);
  return (
    <div className="col-span-full mt-2 min-w-0 space-y-1.5 text-label text-ink-2">
      {notes.length > 0 || closed ? (
        <DetailAuditDisclosure
          testId="project-agent-history"
          toggleTestId="project-agent-history-toggle"
          title={t("todos.project_recorders")}
          summary={closed ? undefined : state}
          expanded={expanded}
          onToggle={() => setExpanded(!expanded)}
        >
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
          {closed && record.next && (
            <p className="mt-2 break-words">
              <strong>{t("todos.project_past_next")}</strong>
              {record.next_at && <> · <time dateTime={record.next_at}>{new Date(record.next_at).toLocaleString(currentLanguage())}</time></>}
              {" · "}{record.next}
            </p>
          )}
        </DetailAuditDisclosure>
      ) : <p>{state}</p>}
      {!closed && record.waiting_for_model && <p>{t("todos.project_model_wait")}</p>}
      {!closed && record.next && <p className="break-words"><strong>{t("todos.project_next")}</strong> · {record.next}</p>}
    </div>
  );
}
