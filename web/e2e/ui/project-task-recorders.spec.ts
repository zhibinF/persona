import { AGENT_ID, AGENT_SESSION, AT, expect, MAIN_ID, test } from "./fixtures/mock-hub";
import type { Todo } from "../../src/lib/todos";

const draft: Todo = {
  id: "todo_sp_demo", title: "Prepare release notes", project: "release", notes: "Include all user-visible changes.",
  origin: MAIN_ID, project_workflow: true, project_status: "ready", created_at: AT, updated_at: AT,
  agents: [],
};

test("a project draft exists without any execution", async ({ openApp }) => {
  const page = await openApp({ path: "/todos?id=" + draft.id, todos: [draft] });
  const detail = page.getByTestId("todo-detail");
  await expect(detail.getByTestId("todo-detail-status")).toHaveText("Not started");
  await expect(detail.getByRole("region", { name: "Execution history" })).toHaveCount(0);
  await expect(detail.getByTestId("task-completion-check")).toHaveCount(0);
});

for (const theme of ["light", "dark"] as const) {
  test(`workers have separate histories and suggestions (${theme})`, async ({ openApp }, info) => {
    const todo: Todo = {
      ...draft, project_status: "working",
      agents: ["Author", "Reviewer"].map((title) => ({ machine_id: "demo", session_id: title === "Reviewer" ? AGENT_ID : "author", title, cwd: "/demo/project", linked_at: AT })),
      project_recorders: [
        { machine: "demo", session: "author", state: "delivered", next: "Read the draft", notes: [{ at: AT, seq: 3, kind: "decision", text: "Grouped notes by audience" }] },
        { machine: "demo", session: AGENT_ID, state: "working", notes: [{ at: AT, seq: 1, kind: "progress", text: "Checking coverage" }] },
      ],
    };
    const page = await openApp({ theme, path: "/todos?id=" + todo.id, todos: [todo] });
    const detail = page.getByTestId("todo-detail");
    await expect(detail.getByTestId("todo-detail-status")).toHaveText("In progress");
    await expect(detail.getByTestId("task-completion-check")).toHaveCount(0);
    await expect(detail.getByTestId("todo-add-chip-repo")).toHaveCount(0);
    const cards = detail.getByTestId("todo-agent-card");
    await expect(cards).toHaveCount(2);
    const author = cards.filter({ hasText: "Author" });
    const reviewer = cards.filter({ hasText: AGENT_SESSION.title });
    await expect(detail.getByText("Author", { exact: true })).toHaveCount(1);
    await expect(author).toContainText("Awaiting your decision");
    await expect(author.getByText("Grouped notes by audience")).toBeHidden();
    await expect(author.getByText(/Read the draft/)).toBeVisible();
    await author.getByRole("button", { name: /Execution history/ }).click();
    await expect(author.getByText("Grouped notes by audience")).toBeVisible();
    await expect(reviewer.getByText("Checking coverage")).toBeHidden();
    await reviewer.getByRole("button", { name: /Execution history/ }).click();
    await expect(reviewer.getByText("Checking coverage")).toBeVisible();
    await expect(reviewer).not.toContainText("Read the draft");
    await detail.getByTestId("todo-current-agents").scrollIntoViewIfNeeded();
    await page.screenshot({ path: info.outputPath("recorders-" + theme + ".png") });
    await reviewer.getByTestId("todo-agent-open").click();
    await expect(page).toHaveURL(new RegExp(AGENT_ID));
  });
}

test("a released worker keeps its history in the existing participated list", async ({ openApp }) => {
  const todo: Todo = {
    ...draft, project_status: "delivered",
    agents: [{ machine_id: "demo", session_id: "writer", title: "Writer", linked_at: AT, released_at: AT }],
    project_recorders: [{ machine: "demo", session: "writer", state: "delivered",
      notes: [{ seq: 1, at: AT, kind: "delivery", text: "Handed over the draft" }] }],
  };
  const page = await openApp({ path: "/todos?id=" + todo.id, todos: [todo] });
  const detail = page.getByTestId("todo-detail");
  await detail.getByRole("button", { name: /Took part/i }).click();
  await detail.getByRole("button", { name: /Execution history/ }).click();
  await expect(detail.getByText("Handed over the draft")).toBeVisible();
});

test("the project board shows the card and its latest worker progress", async ({ openApp }) => {
  const card: Todo = { ...draft, project_status: "delivered", project_recorders: [{
    machine: "demo", session: "author", state: "delivered",
    notes: [{ seq: 7, at: AT, kind: "delivery", text: "Published the draft for review" }],
  }] };
  const page = await openApp({ path: "/todos", todos: [card] });
  await page.getByRole("radio", { name: "Board", exact: true }).click();
  const group = page.getByTestId("todo-board-group").filter({ hasText: card.title });
  await expect(group).toContainText("release");
  await expect(group).toContainText("Awaiting your decision");
  await expect(group).toContainText("Published the draft for review");
});
