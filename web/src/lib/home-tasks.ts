// The overview's "Tasks in progress" (#6450, the web side of the Lark bot's /tasks, #5432): every open task, manual ones
// too, using the Tasks page's order with active subtasks ranked as work in progress. Pure, so the section and its count agree.
import { stateOf } from "./format";
import type { TodoStepCount } from "./todo-view-wire";
import {
  compareRankedTodos, heldDelivery, isCancelled, isClosedForHistory, shownStatus, todoRank, todoRestLook, todoStatus,
  type SessionLookup, type Todo, type TodoStatus,
} from "./todos";
import { waitOf, type WaitReason } from "./todo-wait-reason";
import type { Session } from "./types";

/** How many tasks the overview lists; the rest are a "See all" away. */
export const HOME_TASKS_MAX = 6;

export interface HomeTask {
  todo: Todo;
  status: TodoStatus;
  /** Agents linked and not released, as the Tasks page counts them. */
  agents: number;
  /** The agent its card names (#10904): of those whose rows the page has, the one working, else the one that moved last.
   *  Absent while none of their rows is read. */
  lead?: Session;
  /** What it waits on while its status is Waiting (#11090, lib/todo-wait-reason.ts waitOf): its status pill says so. */
  wait?: WaitReason;
  subtasks?: TodoStepCount;
  /** The card can show child work in place of the parent's plain rest state. */
  subtasksWorking: boolean;
}

const ms = (at: string | undefined) => {
  const v = at ? Date.parse(at) : 0;
  return Number.isNaN(v) ? 0 : v;
};
/** When an agent last moved, as the Tasks page's triage reads it (lastActivity). */
const movedAt = (s: Session) => Math.max(ms(s.updated_at), ms(s.state_since));

/** The working agent (the one that moved last when several are), else the one that moved last; undefined with no row. */
export function leadAgent(rows: Session[]): Session | undefined {
  let lead: Session | undefined;
  for (const s of rows) {
    if (!lead) { lead = s; continue; }
    const working = stateOf(s) === "working", leadWorking = stateOf(lead) === "working";
    if (working !== leadWorking ? working : movedAt(s) > movedAt(lead)) lead = s;
  }
  return lead;
}

function subtaskProgress(todo: Todo, children: Todo[] | undefined, lookup: SessionLookup): { count: TodoStepCount; working: boolean } | undefined {
  // The projected count includes children outside the loaded list.
  const summary = todo.child_summary;
  if (summary && summary.total > 0) {
    return { count: { done: summary.done, total: summary.total }, working: summary.working > 0 };
  }
  const steps = todo.view?.steps;
  if (steps && steps.total > 0) {
    return { count: steps, working: todo.view?.section === "working" || todo.view?.phase === "working" };
  }
  if (!children?.length) return undefined;
  let done = 0;
  let working = false;
  for (const child of children) {
    if (isClosedForHistory(child)) {
      done++;
    } else if (!working) {
      const status = todoStatus(child, lookup);
      working = status === "working" || status === "waiting";
    }
  }
  return { count: { done, total: children.length }, working };
}

function showsPlainRestStatus(todo: Todo, status: TodoStatus, now: number): boolean {
  return (status === "follow_up" || status === "not_started") && shownStatus(todo, status) === status &&
    !isCancelled(todo) && todo.supervision?.state !== "user_check" && !todo.wait && !heldDelivery(todo) &&
    !todoRestLook(todo, status, now);
}

/** lookup is the page's sessions with the cards answered here applied (answeredLookup), as the Tasks page reads them. */
export function homeTasks(todos: Todo[], lookup: SessionLookup, max = HOME_TASKS_MAX): { rows: HomeTask[]; total: number } {
  const children = new Map<string, Todo[]>();
  for (const todo of todos) {
    const parent = todo.part_of;
    if (!parent || parent === todo.id) continue;
    const siblings = children.get(parent);
    if (siblings) siblings.push(todo);
    else children.set(parent, [todo]);
  }
  const now = Date.now();
  const open = todos.filter((todo) => !todo.done_at).map((todo) => {
    const section = todo.view?.section;
    const status = section === "needs_you" || (todo.project_workflow && section === "working") ? section : todoStatus(todo, lookup);
    const progress = subtaskProgress(todo, children.get(todo.id), lookup);
    const subtasksWorking = Boolean(progress?.working && progress.count.done < progress.count.total && showsPlainRestStatus(todo, status, now));
    const rank = todoRank(todo, subtasksWorking ? "working" : status);
    return { todo, status, rank, subtasksWorking, subtasks: progress?.count };
  });
  open.sort((a, b) => compareRankedTodos(a.todo, b.todo, a.rank, b.rank));
  const rows = open.slice(0, max).map(({ todo, status, subtasks, subtasksWorking }): HomeTask => {
    const linked = (todo.agents ?? []).filter((a) => !a.released_at);
    const read = linked.map((a) => lookup(a.machine_id, a.session_id)).filter((s): s is Session => Boolean(s && !s.deleted));
    return { todo, status, agents: linked.length, lead: leadAgent(read), wait: waitOf(todo, status, lookup), subtasks, subtasksWorking };
  });
  return { rows, total: open.length };
}
