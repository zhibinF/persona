import { AT, expect, MAIN_ID, test } from "./fixtures/mock-hub";
import type { Todo } from "../../src/lib/todos";

const draft: Todo = {
  id: "todo_sp_demo", title: "Prepare release notes", project: "release", notes: "Include all user-visible changes.",
  origin: MAIN_ID, project_workflow: true, project_status: "ready", created_at: AT, updated_at: AT,
  agents: [],
};

test("a project draft exists without any execution", async ({ openApp }) => {
  const page = await openApp({ path: "/todos?id=" + draft.id, todos: [draft] });
  const section = page.getByRole("region", { name: "Execution history" });
  await expect(section.getByRole("heading")).toContainText("Not started");
  await expect(section.locator("details")).toHaveCount(0);
});

for (const theme of ["light", "dark"] as const) {
  test(`workers have separate histories and suggestions (${theme})`, async ({ openApp }, info) => {
    const todo: Todo = {
      ...draft, project_status: "working",
      agents: ["Author", "Reviewer"].map((title) => ({ machine_id: "demo", session_id: title.toLowerCase(), title, cwd: "/demo/project", linked_at: AT })),
      project_recorders: [
        { machine: "demo", session: "author", state: "delivered", next: "Read the draft", notes: [{ at: AT, seq: 3, kind: "decision", text: "Grouped notes by audience" }] },
        { machine: "demo", session: "reviewer", state: "working", notes: [{ at: AT, seq: 1, kind: "progress", text: "Checking coverage" }] },
      ],
    };
    const page = await openApp({ theme, path: "/todos?id=" + todo.id, todos: [todo] });
    const section = page.getByRole("region", { name: "Execution history" });
    await expect(section.getByRole("heading")).toContainText("In progress");
    const author = section.locator("details").filter({ hasText: "Author" });
    const reviewer = section.locator("details").filter({ hasText: "Reviewer" });
    await author.locator("summary").click();
    await expect(author).toContainText("Awaiting your decision");
    await expect(author.getByText(/Grouped notes by audience/)).toBeVisible();
    await expect(author).toContainText("Read the draft");
    await reviewer.locator("summary").click();
    await expect(reviewer.getByText(/Checking coverage/)).toBeVisible();
    await expect(reviewer).not.toContainText("Read the draft");
    await section.screenshot({ path: info.outputPath("recorders-" + theme + ".png") });
  });
}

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
