package assistant

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/ai"
	"github.com/nwverse/persona/server/internal/assistant/todo/projection"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/kb"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestProjectWorkflowOwnerStart(t *testing.T) {
	t.Run("memory", func(t *testing.T) { checkProjectWorkflow(t, nil, true) })
	t.Run("unassigned", func(t *testing.T) { checkProjectWorkflow(t, nil, false) })
	t.Run("postgres", func(t *testing.T) { checkProjectWorkflow(t, todoTestDB(t), false) })
}
func checkProjectWorkflow(t *testing.T, database *db.DB, assigned bool) {
	t.Setenv("PERSONA_PROJECT_TASKS", "1")
	f := newFakeHub().withMachine()
	f.sessions["box"] = nil
	f.ownModels = true
	f.hello.KB = &KBSettings{}
	var s *Service
	if database == nil {
		s = withSettings(t, f, New(Options{Hub: f, Logf: testLogf(t), KB: &KBOptions{Dir: t.TempDir()}}))
		t.Cleanup(s.kbEnd)
	} else {
		s = newKBServiceOn(t, f, database)
	}
	s.mainPlansWait = false
	s.briefsOptional = false
	f.startReply = func(_ map[string]any, session *proto.Session) *proto.StartInstead {
		session.SessionID = "worker-" + session.SessionID
		return nil
	}
	setSettings(t, s, func(cfg *Settings) { cfg.Main = "conv1"; cfg.MachineID = "server" })
	ctx := context.Background()
	args := map[string]string{"title": "Release notes", "notes": "Cover all changes. Old card note: ask the owner to click Start."}
	if assigned {
		if _, err := kbEng(t, s).Apply(kb.KindProject, "Example", kb.Update{Name: "Example", Kind: "long"}); err != nil {
			t.Fatal(err)
		}
		args["project"] = "Example"
	}
	raw, _ := json.Marshal(args)
	for range 2 {
		if _, err := s.toolTodoCreate(ctx, "server", "conv1", raw); err != nil {
			t.Fatal(err)
		}
	}
	card := onlyTodo(s)
	if !projectTaskID(card.ID) || (card.Project != "") != assigned || len(card.Agents) != 0 || card.Supervision != nil {
		t.Fatalf("draft: %+v", card)
	}
	if _, err := s.runTool(ctx, "server", "conv1", "agent_start", json.RawMessage("{}")); err == nil {
		t.Fatal("unconfirmed direct start allowed")
	}
	for i := 0; i < 2; i++ {
		args := reuseArgs(true, card.ID)
		if i == 1 {
			args = json.RawMessage(strings.ReplaceAll(string(args), "把 1.3 版发出去", "Review the release notes"))
		}
		result, err := s.toolTaskPlanFrom(ctx, "server", "conv1", args)
		if err != nil {
			t.Fatalf("plan %d: %v", i, err)
		}
		if !strings.Contains(result, "needs the user's Start") {
			t.Fatalf("did not wait for owner: %s", result)
		}
		id := strings.Fields(result)[1]
		plan, err := s.loadPlan(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		if plan.Tasks[0].Project != card.Project || strings.Contains(plan.Tasks[0].Prompt, "click Start") {
			t.Fatalf("worker assignment leaked dispatch instructions or changed project: %+v", plan.Tasks[0])
		}
		if _, err := s.startPlan(ctx, id, nil, false); err == nil {
			t.Fatal("automatic start accepted")
		}
		if got := len(todoNow(s, card.ID).Agents); got != i {
			t.Fatalf("started before confirmation: %d", got)
		}
		w := request(s, "POST", "/api/v1/task-plans/"+id+"/start", "{}")
		if w.Code != 200 {
			t.Fatalf("owner start: %d %s", w.Code, w.Body)
		}
		waitFor(t, "worker linked and start settled", func() bool {
			return len(todoNow(s, card.ID).Agents) == i+1 && !s.taskStartOnWay(card.ID)
		})
		if again := request(s, "POST", "/api/v1/task-plans/"+id+"/start", "{}"); again.Code != 200 {
			t.Fatalf("duplicate confirm: %s", again.Body)
		}
	}
	f.mu.Lock()
	starts := append([]map[string]any(nil), f.starts...)
	f.mu.Unlock()
	if len(starts) != 2 {
		t.Fatalf("expected two worker starts, got %d", len(starts))
	}
	for _, start := range starts {
		prompt, _ := start["prompt"].(string)
		landing := i18n.T(s.lang(ctx), "assistant-tasks.worker_on_machine", i18n.Args{"machine": "box"})
		if !strings.HasPrefix(prompt, landing+"\n\n") || strings.Count(prompt, landing) != 1 {
			t.Fatalf("missing actual worker machine in first message: %q", prompt)
		}
	}
	got := todoNow(s, card.ID)
	if got.Supervision != nil || !got.Agents[0].active() || !got.Agents[1].active() || todoCount(s) != 1 {
		t.Fatalf("joined workers: %+v", got)
	}
	if s, ok := s.ensureSupervisor(ctx, got.ID); ok {
		t.Fatalf("unexpected automatic supervisor: %+v", s)
	}
	if autoDoneSkip(got, time.Now(), true) != "owner_decides" {
		t.Fatal("task could auto-close")
	}
	// Exercise persisted observation, owner notification and the same worker after a manager reload.
	worker := got.Agents[0]
	f.setSessions(worker.MachineID, proto.Session{MachineID: worker.MachineID, SessionID: worker.SessionID, Agent: "claude", State: proto.StateIdle, Status: proto.StatusIdle, Cwd: worker.Cwd})
	f.mu.Lock()
	f.items = []proto.Item{{Seq: 1, TS: time.Now().UTC(), Role: "assistant", Kind: "text", Text: "The release notes are ready."}}
	f.mu.Unlock()
	model := projectTestModel(`{"state":"delivered","next":"Review the notes","notes":[{"seq":1,"kind":"delivery","text":"Release notes prepared"}]}`)
	if err := s.observeProjectWorker(ctx, todoNow(s, card.ID), worker, projectTestModel("invalid response")); err == nil {
		t.Fatal("failed recorder response accepted")
	}
	stalled := todoNow(s, card.ID).Recorders
	if len(stalled) != 1 || !stalled[0].WaitingForModel || stalled[0].Cursor != 0 {
		t.Fatalf("unread evidence after failure: %+v", stalled)
	}
	// The real worker finished even though the recorder is still throttled.
	f.setSessions(worker.MachineID, proto.Session{MachineID: worker.MachineID, SessionID: worker.SessionID, State: proto.StateIdle, Status: proto.StatusDone})
	if err := s.observeProjectWorker(ctx, todoNow(s, card.ID), worker, projectTestModel("unavailable")); err != nil {
		t.Fatal(err)
	}
	reported := todoNow(s, card.ID).Recorders[0]
	if reported.State != "summarizing" || reported.ReplySeq != 1 || reported.Cursor != 0 || reported.ReplyText == "" || reported.Notice != "" {
		t.Fatalf("delivery lost or timeline skipped: %+v", reported)
	}
	f.mu.Lock()
	for _, push := range f.pushes {
		if strings.HasPrefix(push.RelatedKey, "project-delivery:"+card.ID+":") {
			t.Fatalf("notified before summary: %s", push.RelatedKey)
		}
	}
	f.mu.Unlock()
	// Cover repeated model outages on the unassigned path. Advance the stored retry
	// deadline between calls to simulate scheduler ticks without sleeping.
	expectedNotices := 1
	if !assigned {
		expectedNotices++
		clearBackoff := func() {
			_, err := s.updateTaskRuntime(ctx, card.ID, func(_ Todo, st *todoStage) (bool, error) {
				st.Recorders = append([]projectRecorder(nil), st.Recorders...)
				st.Recorders[0].RetryAt = nil
				return true, nil
			})
			if err != nil {
				t.Fatal(err)
			}
		}
		for attempt := 1; attempt <= 4; attempt++ {
			var failure error = context.DeadlineExceeded
			expectKind := "timeout"
			if attempt%2 == 0 {
				failure = &ai.PausedError{Pause: ai.Pause{Reason: ai.ReasonBusy, Until: time.Now().Add(5 * time.Minute)}}
				expectKind = "cooldown"
			}
			if err := s.observeProjectWorker(ctx, todoNow(s, card.ID), worker, projectModelFailure{failure}); err == nil {
				t.Fatal("model outage was lost")
			}
			rec := todoNow(s, card.ID).Recorders[0]
			if rec.Failures != attempt || rec.FailureKind != expectKind || rec.LastAttemptAt == nil || rec.RetryAt == nil || rec.State != "summarizing" || rec.Cursor != 0 || (rec.WarnedSeq != 0) != (attempt >= 3) {
				t.Fatalf("attempt %d: %+v", attempt, rec)
			}
			if err := s.observeProjectWorker(ctx, todoNow(s, card.ID), worker, model); err != nil || todoNow(s, card.ID).Recorders[0].Failures != attempt {
				t.Fatal("did not respect retry deadline")
			}
			clearBackoff()
		}
	}
	for range 2 {
		if err := s.observeProjectWorker(ctx, todoNow(s, card.ID), worker, model); err != nil {
			t.Fatal(err)
		}
	}
	f.mu.Lock()
	notices := 0
	for _, push := range f.pushes {
		if strings.HasPrefix(push.RelatedKey, "project-delivery:"+card.ID+":") {
			notices++
		}
	}
	f.mu.Unlock()
	if notices != expectedNotices {
		t.Fatalf("want %d notifications including outage warnings, got %d", expectedNotices, notices)
	}
	saved := todoNow(s, card.ID)
	if len(saved.Recorders) != 1 || saved.Recorders[0].State != "delivered" || saved.Recorders[0].WaitingForModel || saved.Recorders[0].RetryAt != nil || len(saved.Recorders[0].Notes) != 1 || saved.Recorders[0].Notice != "" || projectStatus(saved) != "working" {
		t.Fatalf("stored record: %+v", saved.Recorders)
	}
	response, err := s.toolTodoGet(ctx, "server", "conv1", json.RawMessage(`{"id":"`+card.ID+`"}`))
	if err != nil || !strings.Contains(response, "Review the notes") {
		t.Fatalf("main cannot read recorded advice: %s %v", response, err)
	}
	if database != nil {
		fresh := newKBServiceOn(t, f, database)
		if err := fresh.ensureTodosLoaded(ctx); err != nil {
			t.Fatal(err)
		}
		recovered := todoNow(fresh, card.ID)
		if len(recovered.Recorders) != 1 || recovered.Recorders[0].Cursor != 1 || len(recovered.Agents) != 2 {
			t.Fatalf("reloaded card: %+v", recovered)
		}
	}
	for _, allow := range []bool{false, true} {
		ack := make(chan error, 1)
		go func() {
			args, _ := json.Marshal(map[string]string{"machine": worker.MachineID, "session_id": worker.SessionID, "text": "Please review"})
			_, err := s.runTool(ctx, "server", "conv1", "agent_send", args)
			ack <- err
		}()
		ix := waitAgentModesCard(t, s)
		if !ix.OwnerProposal || !strings.Contains(ix.Summary, "Please review") {
			t.Fatal("proposal lacks the message")
		}
		answerAgentModesCard(t, s, ix.ID, proto.Resolution{Allow: &allow})
		err := <-ack
		if (err == nil) != allow {
			t.Fatalf("send with approval=%v: %v", allow, err)
		}
	}
	f.mu.Lock()
	sent := 0
	for _, msg := range f.agentSent {
		if msg["text"] == "Please review" {
			sent++
		}
	}
	f.mu.Unlock()
	if sent != 1 {
		t.Fatalf("want exactly one worker message, got %d", sent)
	}
	if assigned {
		resp := request(s, "PATCH", "/api/v1/todos/"+card.ID, `{"project":""}`)
		if resp.Code != 200 {
			t.Fatalf("clear project: %s", resp.Body)
		}
		got := todoNow(s, card.ID)
		if got.Project != "" || len(got.Agents) != 2 || len(got.Recorders) != 1 {
			t.Fatalf("unassign lost task state: %+v", got)
		}
	}
	api := request(s, "GET", "/api/v1/todos", "")
	if api.Code != 200 || !strings.Contains(api.Body.String(), `"project_status":"working"`) || !strings.Contains(api.Body.String(), "Release notes prepared") {
		t.Fatalf("project card API: %d %s", api.Code, api.Body)
	}

}

type projectModelFailure struct{ err error }

func (m projectModelFailure) JSON(context.Context, string, string, any) error { return m.err }

type projectTestModel string

func (m projectTestModel) JSON(_ context.Context, _, _ string, out any) error {
	return json.Unmarshal([]byte(m), out)
}

func TestProjectWorkflowRecorder(t *testing.T) {
	at := time.Now().UTC()
	e := []recorderEvidence{{Seq: 3, At: at, Role: "assistant", Kind: "text", Text: "Delivered the notes."}}
	r := projectRecorder{Machine: "box", Session: "author", State: "working"}
	model := projectTestModel(`{"state":"delivered","next":"Review the notes","notes":[{"seq":3,"kind":"delivery","text":"Notes delivered"},{"seq":200,"kind":"decision","text":"Unknown"}]}`)
	next, err := summarizeProjectWorker(context.Background(), model, Todo{Title: "Notes"}, r, proto.StateIdle, e, "en")
	if err != nil || len(next.Notes) != 1 || !next.Notes[0].At.Equal(at) || next.Notice == "" || next.Next == "" {
		t.Fatalf("record=%+v err=%v", next, err)
	}
	for _, runtime := range []string{proto.StateWorking, proto.StateNeedsYou} {
		held, err := summarizeProjectWorker(context.Background(), model, Todo{}, r, runtime, e, "en")
		if err != nil || held.Notice != "" || held.State == "delivered" {
			t.Fatalf("early delivery: %+v %v", held, err)
		}
	}
	card := Todo{Agents: []TodoAgent{{MachineID: "box", SessionID: "author"}, {MachineID: "box", SessionID: "reviewer"}}, Recorders: []projectRecorder{next}}
	if projectStatus(card) != "working" {
		t.Fatal("reviewer is still at work")
	}
	card.Recorders = append(card.Recorders, projectRecorder{Machine: "box", Session: "reviewer", State: "delivered"})
	if section, _ := classifyBoardSection(listedTodo{Todo: Todo{ID: "todo_sp_check", Agents: card.Agents, Recorders: card.Recorders}}); section != boardSectionNeedsYou {
		t.Fatalf("board placement: %s", section)
	}
	card.ID = "todo_sp_check"
	facts := projectionFacts(listedTodo{Todo: card}, nil, time.UTC)
	for _, canonical := range []*assistantwire.TodoDisplayState{nil, {Lifecycle: "open", Section: "working"}} {
		facts.Canonical = canonical
		view := projection.View(facts, at)
		if view.Section != assistantwire.TodoListSectionNeedsYou || view.Reason != assistantwire.TodoReasonOwnerDecides {
			t.Fatalf("delivered card in the main conversation: %+v", view)
		}
	}
	card.DoneAt = &at
	if projection.View(projectionFacts(listedTodo{Todo: card}, nil, time.UTC), at).Reason == assistantwire.TodoReasonOwnerDecides {
		t.Fatal("closed card still waits for owner")
	}
	card.DoneAt = nil
	if projectStatus(card) != "delivered" {
		t.Fatal("both workers delivered")
	}
}

func TestProjectWorkflowFailedStart(t *testing.T) {
	now := time.Now().UTC()
	card := &Todo{ID: "todo_sp_failure", Origin: "main", CreatedAt: now}
	rows := map[string]*Todo{card.ID: card}
	plan := &TaskPlan{State: planStarted, CreatedAt: now, UpdatedAt: now, Tasks: []PlanTask{{TodoID: card.ID, Error: "launch refused", run: &db.TodoRun{RunEpoch: 1}}}}
	if !applyProjectAttempts(rows, plan) || projectStatus(*card) != "start_failed" || card.DoneAt != nil {
		t.Fatalf("failed start %+v", card)
	}
	listed := listedTodo{Todo: *card}
	section, _ := classifyBoardSection(listed)
	f := projectionFacts(listed, nil, time.UTC)
	f.Canonical = &assistantwire.TodoDisplayState{Lifecycle: "open", Section: "working"}
	v := projection.View(f, now)
	if section != boardSectionNeedsYou || v.Section != assistantwire.TodoListSectionNeedsYou || v.Reason != assistantwire.TodoReasonFailedStart {
		t.Fatalf("wrong failure placement %+v", v)
	}
	card.Agents = []TodoAgent{{MachineID: "box", SessionID: "later", LinkedAt: now.Add(time.Hour)}}
	card.Recorders = []projectRecorder{{Machine: "box", Session: "later", State: "blocked"}}
	if got := formatTodo(*card); got.ProjectStatus != "blocked" || got.ProjectStartError != "" {
		t.Fatalf("old failure masked later worker: %+v", got)
	}
	card.Agents, card.Recorders = nil, nil
	older := *plan
	older.Tasks = append([]PlanTask{}, plan.Tasks...)
	plan.Tasks[0].run = &db.TodoRun{RunEpoch: 2}
	plan.Tasks[0].Error = ""
	if !applyProjectAttempts(rows, plan) || applyProjectAttempts(rows, &older) || projectStatus(*card) != "ready" {
		t.Fatal("a stale failure survived a retry")
	}
}
