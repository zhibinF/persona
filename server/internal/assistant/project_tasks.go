package assistant

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/ai"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/proto"
)

// The prefix is assigned only at creation. Historical cards retain their workflow across restarts.
func projectTaskID(id string) bool { return strings.HasPrefix(id, "todo_sp_") }

func projectTasksEnabled() bool { return os.Getenv("PERSONA_PROJECT_TASKS") == "1" }

func (s *Service) projectCardReceipt(ctx context.Context, t Todo, self string) (string, error) {
	if _, err := s.appendFeedOnce(ctx, "project-card:"+t.ID, self, feedTask, t.ID, nil); err != nil {
		return "", err
	}
	return "To-do saved. No new Agent started. To propose an execution, use task_plan with todo_id " + t.ID + ": " + t.Title, nil
}

func (s *Service) confirmProjectMessage(ctx context.Context, machine, self string, t Todo, sid, text string, args json.RawMessage) error {
	now := time.Now().UTC()
	ix := proto.Interaction{ID: "ix_" + randomHex(8), MachineID: machine, SessionID: self, Kind: proto.IxPermission, ToolName: "agent_send", OwnerProposal: true, Summary: t.Title + " · " + sid + "\n" + text, ToolInput: args, SessionTitle: "Persona", CreatedAt: now, ExpiresAt: now.Add(15 * time.Minute)}
	reply, err := s.ask(withCard(ctx, cardSecretForm), ix)
	if err != nil {
		return err
	}
	if !validInternalAnswer(ix, reply) {
		return errors.New("the owner did not approve this message")
	}
	return nil
}

type projectNote struct {
	Seq  int       `json:"seq"`
	At   time.Time `json:"at"`
	Kind string    `json:"kind"`
	Text string    `json:"text"`
}

type projectRecorder struct {
	ReplyText       string        `json:"reply_text,omitempty"`
	LastAttemptAt   *time.Time    `json:"last_attempt_at,omitempty"`
	RetryAt         *time.Time    `json:"retry_at,omitempty"`
	FailureKind     string        `json:"failure_kind,omitempty"`
	Failures        int           `json:"failures,omitempty"`
	WarnedSeq       int           `json:"warned_seq,omitempty"`
	WaitingForModel bool          `json:"waiting_for_model,omitempty"`
	Machine         string        `json:"machine"`
	Session         string        `json:"session"`
	ReplySeq        int           `json:"reply_seq,omitempty"`
	NextAt          *time.Time    `json:"next_at,omitempty"`
	Cursor          int           `json:"cursor"`
	State           string        `json:"state"`
	Runtime         string        `json:"runtime"`
	Next            string        `json:"next,omitempty"`
	Notes           []projectNote `json:"notes,omitempty"`
	Notice          string        `json:"notice,omitempty"`
}

func recorderIndex(rs []projectRecorder, mid, sid string) int {
	return slices.IndexFunc(rs, func(r projectRecorder) bool { return r.Machine == mid && r.Session == sid })
}

func (s *Service) projectRecorderLoop(ctx context.Context) {
	tick := time.NewTicker(30 * time.Second)
	defer tick.Stop()
	for {
		if ctx.Err() != nil {
			return
		}
		s.observeProjects(ctx)
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

func (s *Service) observeProjects(ctx context.Context) {
	if err := s.ensureTodosLoaded(ctx); err != nil {
		return
	}
	var cards []Todo
	s.todos.mu.RLock()
	for _, t := range s.todos.todos {
		if projectTaskID(t.ID) && t.DoneAt == nil && len(t.Agents) > 0 {
			cards = append(cards, copyTodoLocked(t))
		}
	}
	s.todos.mu.RUnlock()
	for _, t := range cards {
		for _, a := range t.Agents {
			if ctx.Err() != nil {
				return
			}
			if !a.active() {
				continue
			}
			call, cancel := context.WithTimeout(ctx, 2*time.Minute)
			err := s.observeProjectWorker(call, t, a, s.purposeModel("inbox.judge"))
			cancel()
			if err != nil && ctx.Err() == nil {
				s.logf("project recorder %s/%s: %v", t.ID, short(a.SessionID), err)
			}
		}
	}
}

type recorderEvidence struct {
	Seq    int       `json:"seq"`
	At     time.Time `json:"at"`
	Role   string    `json:"role"`
	Kind   string    `json:"kind"`
	Text   string    `json:"text,omitempty"`
	Tool   string    `json:"tool,omitempty"`
	Failed bool      `json:"failed,omitempty"`
}

// A completed turn with a final assistant message is ready for the owner to read.
// StatusDone alone can also follow an interruption or a tool call.
func projectFinalReply(items []proto.Item, linked time.Time) *proto.Item {
	for i := len(items) - 1; i >= 0; i-- {
		it := &items[i]
		if it.Kind == "turn_duration" {
			continue
		}
		if it.Role == "assistant" && it.Kind == "text" && !it.IsError && !it.TS.Before(linked) && strings.TrimSpace(it.Text) != "" {
			return it
		}
		return nil
	}
	return nil
}

func (s *Service) observeProjectWorker(ctx context.Context, t Todo, a TodoAgent, model jsonModel) error {
	prior := projectRecorder{Machine: a.MachineID, Session: a.SessionID, State: "working"}
	if i := recorderIndex(t.Recorders, a.MachineID, a.SessionID); i >= 0 {
		prior = t.Recorders[i]
	}
	if prior.Notice != "" {
		return s.notifyProjectDelivery(ctx, t, prior)
	}
	session, ok := s.session(ctx, a.MachineID, a.SessionID)
	if !ok {
		return nil
	}
	var page struct {
		Items     []proto.Item `json:"items"`
		MoreAfter bool         `json:"more_after"`
	}
	runtime := session.FoldedState()
	ended := session.Status == proto.StatusDone && (runtime == proto.StateIdle || runtime == proto.StateUnread) &&
		!session.BackgroundWorking && len(session.Queued) == 0 && session.TurnError == "" && session.TurnErrorKind == ""
	var reply *proto.Item
	if ended {
		var tail struct {
			Items []proto.Item `json:"items"`
		}
		if err := s.call(ctx, a.MachineID, DeviceSessionItems, map[string]any{"session_id": a.SessionID, "limit": 12, "lazy_images": true}, &tail); err != nil {
			return err
		}
		reply = projectFinalReply(tail.Items, a.LinkedAt)
	}
	if reply != nil && (reply.Seq > prior.ReplySeq || (reply.Seq == prior.ReplySeq && prior.ReplyText == "" && prior.State != "working")) {
		next := prior
		next.ReplySeq, next.ReplyText = reply.Seq, clip(reply.Text, 16000)
		if prior.Cursor < reply.Seq {
			next.State, next.Next, next.NextAt = "summarizing", "", nil
			next.Failures, next.RetryAt, next.FailureKind, next.WaitingForModel = 0, nil, "", false
		}
		if session.AwaitsReply {
			next.State = "blocked"
		}
		return s.saveProjectRecorder(ctx, t, a, prior, next)
	}
	if runtime == proto.StateWorking && prior.ReplySeq != 0 && prior.State != "working" {
		next := prior
		next.State, next.Next, next.NextAt = "working", "", nil
		next.ReplyText, next.Failures, next.RetryAt, next.FailureKind, next.WaitingForModel = "", 0, nil, "", false
		return s.saveProjectRecorder(ctx, t, a, prior, next)
	}
	if prior.RetryAt != nil && time.Now().Before(*prior.RetryAt) {
		return nil
	}
	if err := s.call(ctx, a.MachineID, DeviceSessionItems, map[string]any{"session_id": a.SessionID, "after_seq": prior.Cursor, "limit": 49, "lazy_images": true}, &page); err != nil {
		return err
	}
	var evidence []recorderEvidence
	for _, it := range page.Items {
		if it.Seq <= prior.Cursor {
			continue
		}
		evidence = append(evidence, recorderEvidence{it.Seq, it.TS, it.Role, it.Kind, clipMiddle(it.Text, 1600), it.ToolName, it.IsError})
	}
	slices.SortFunc(evidence, func(a, b recorderEvidence) int { return a.Seq - b.Seq })
	if len(evidence) == 0 && (runtime == prior.Runtime || prior.Cursor == 0) {
		return nil
	}
	if len(evidence) == 0 {
		// A status transition can arrive after the last text. Re-read that piece of evidence before classifying delivery.
		if err := s.call(ctx, a.MachineID, DeviceSessionItems, map[string]any{"session_id": a.SessionID, "limit": 1, "lazy_images": true}, &page); err != nil {
			return err
		}
		if len(page.Items) == 0 {
			return nil
		}
		it := page.Items[len(page.Items)-1]
		if it.Seq != prior.Cursor {
			return nil
		}
		evidence = append(evidence, recorderEvidence{it.Seq, it.TS, it.Role, it.Kind, clipMiddle(it.Text, 1600), it.ToolName, it.IsError})
	}
	if page.MoreAfter {
		runtime = proto.StateWorking
	}
	if len(evidence) > 48 {
		evidence = evidence[:48]
		runtime = proto.StateWorking
	}
	attempt := time.Now().UTC()
	started := prior
	started.LastAttemptAt, started.RetryAt = &attempt, nil
	if err := s.saveProjectRecorder(ctx, t, a, prior, started); err != nil {
		return err
	}
	prior = started
	modelCtx, cancel := context.WithTimeout(ctx, 90*time.Second)
	next, modelErr := summarizeProjectWorker(modelCtx, model, t, prior, runtime, evidence, string(s.lang(ctx)))
	cancel()
	finalPage := reply != nil && reply.Seq == prior.ReplySeq && evidence[len(evidence)-1].Seq >= reply.Seq
	if finalPage && modelErr == nil && (next.Next == "" || len(next.Notes) == 0) {
		modelErr = errors.New("final summary omitted the timeline or next step")
	}
	if modelErr != nil {
		// Keep the cursor and the worker's reply. The model can retry this same page.
		next = prior
		next.WaitingForModel = true
		next.Failures++
		retry := time.Now().UTC().Add(30 * time.Second)
		var pause *ai.PausedError
		switch {
		case errors.As(modelErr, &pause):
			next.FailureKind = "cooldown"
			if pause.Until.After(retry) {
				retry = pause.Until.UTC()
			}
		case errors.Is(modelErr, context.DeadlineExceeded):
			next.FailureKind = "timeout"
		default:
			next.FailureKind = "failed"
		}
		next.RetryAt = &retry
		if next.State == "summarizing" && next.Failures >= 3 && next.WarnedSeq != next.ReplySeq {
			next.WarnedSeq = next.ReplySeq
			next.Notice = fmt.Sprintf("%s/%s/%d/unavailable", a.MachineID, a.SessionID, next.ReplySeq)
		}
	} else {
		next.Failures, next.FailureKind, next.RetryAt = 0, "", nil
		if reply != nil && reply.Seq == prior.ReplySeq {
			next.Notice = ""
			switch {
			case !finalPage:
				next.State, next.Next, next.NextAt = prior.State, prior.Next, prior.NextAt
			case prior.State == "summarizing" || prior.Cursor < reply.Seq:
				if next.State != "blocked" {
					next.State = "delivered"
				}
				next.Notice = fmt.Sprintf("%s/%s/%d/summary", a.MachineID, a.SessionID, reply.Seq)
			case prior.State == "delivered" && next.State == "working":
				next.State = prior.State
			}
		}
	}
	return errors.Join(s.saveProjectRecorder(ctx, t, a, prior, next), modelErr)
}

func (s *Service) saveProjectRecorder(ctx context.Context, t Todo, a TodoAgent, prior, next projectRecorder) error {
	changed, err := s.updateTaskRuntime(ctx, t.ID, func(cur Todo, st *todoStage) (bool, error) {
		if !slices.ContainsFunc(cur.Agents, func(link TodoAgent) bool {
			return link.active() && link.MachineID == a.MachineID && link.SessionID == a.SessionID
		}) {
			return false, nil
		}
		i := recorderIndex(st.Recorders, a.MachineID, a.SessionID)
		rs := slices.Clone(st.Recorders)
		if i < 0 {
			rs = append(rs, next)
		} else {
			if rs[i].Cursor != prior.Cursor || rs[i].Runtime != prior.Runtime || rs[i].Notice != prior.Notice || rs[i].ReplySeq != prior.ReplySeq || rs[i].State != prior.State || rs[i].Failures != prior.Failures {
				return false, nil
			}
			rs[i] = next
		}
		st.Recorders = rs
		return true, nil
	})
	if err == nil && changed && next.Notice != "" {
		return s.notifyProjectDelivery(ctx, t, next)
	}
	return err
}

// Each worker has its own persisted cursor and memory. The model only receives data and has no callable tools.
func summarizeProjectWorker(ctx context.Context, model jsonModel, t Todo, prior projectRecorder, runtime string, evidence []recorderEvidence, lang string) (projectRecorder, error) {
	input, err := json.Marshal(map[string]any{"task": t.Title, "brief": clipMiddle(t.Notes, 4000), "previous": prior.Notes[max(0, len(prior.Notes)-12):], "previous_state": prior.State, "runtime": runtime, "evidence": evidence, "language": lang})
	if err != nil {
		return prior, err
	}
	var result struct {
		State string
		Next  string
		Notes []projectNote
	}
	if err := model.JSON(ctx, prompts.ProjectRecorder(os.Getenv("PERSONA_PROJECT_RECORDER_INSTRUCTIONS")), string(input), &result); err != nil {
		return prior, err
	}
	if !slices.Contains([]string{"working", "blocked", "delivered"}, result.State) {
		return prior, errors.New("invalid recorder state")
	}
	next := prior
	next.WaitingForModel = false
	next.Notes = slices.Clone(prior.Notes)
	for _, n := range result.Notes {
		i := slices.IndexFunc(evidence, func(e recorderEvidence) bool { return e.Seq == n.Seq })
		if i < 0 || n.Seq <= prior.Cursor || strings.TrimSpace(n.Text) == "" || !slices.Contains([]string{"progress", "decision", "blocker", "delivery"}, n.Kind) {
			continue
		}
		n.At = evidence[i].At
		n.Text = clip(strings.TrimSpace(n.Text), 800)
		next.Notes = append(next.Notes, n)
	}
	next.Cursor = evidence[len(evidence)-1].Seq
	next.Runtime = runtime
	next.State = result.State
	switch runtime {
	case proto.StateWorking:
		next.State = "working"
	case proto.StateNeedsYou:
		next.State = "blocked"
	}
	next.Next = clip(strings.TrimSpace(result.Next), 800)
	if next.Next != prior.Next {
		next.NextAt = nil
		if next.Next != "" {
			at := time.Now().UTC()
			next.NextAt = &at
		}
	}
	newRequest := slices.ContainsFunc(evidence, func(e recorderEvidence) bool { return e.Seq > prior.Cursor && e.Role == "user" })
	if next.State == "delivered" && (prior.State != "delivered" || newRequest) {
		next.Notice = fmt.Sprintf("%s/%s/%d", next.Machine, next.Session, next.Cursor)
	}
	return next, nil
}

func (s *Service) notifyProjectDelivery(ctx context.Context, t Todo, r projectRecorder) error {
	message := r.Next
	if strings.HasSuffix(r.Notice, "/unavailable") {
		message = i18n.T(s.lang(ctx), "assistant-todos.summary_unavailable")
	}
	text := strings.TrimSpace(t.Title + "\n" + message)
	key := "project-delivery:" + t.ID + ":" + r.Notice
	if _, err := s.appendFeedOnce(ctx, key, t.Origin, feedNotice, t.ID, noticeBody{Text: text}); err != nil {
		return err
	}
	private, _, space := s.todoReminderPrivate(ctx, t, text)
	title, body := s.reminderCopyText(ctx, private, space, t.Title, message)
	if _, err := s.pushResult(withCard(ctx, cardTodoRemind), Notification{CardID: key, RelatedKey: key, Title: title, Body: body, DeviceID: s.settings(ctx).MachineID, SessionID: t.Origin, Level: assistantwire.LevelP1}); err != nil {
		return err
	}
	_, err := s.updateTaskRuntime(ctx, t.ID, func(_ Todo, st *todoStage) (bool, error) {
		i := recorderIndex(st.Recorders, r.Machine, r.Session)
		if i < 0 || st.Recorders[i].Notice != r.Notice {
			return false, nil
		}
		st.Recorders = slices.Clone(st.Recorders)
		st.Recorders[i].Notice = ""
		return true, nil
	})
	return err
}

// A start failure belongs to an execution attempt. It must not close its card
// or release another worker. Run epochs fence older attempts on the same card.
type projectAttempt struct {
	run, reopen          int64
	planCreated, updated time.Time
}

func applyProjectAttempts(cards map[string]*Todo, p *TaskPlan) bool {
	if p.State != planStarted {
		return false
	}
	changed := false
	for _, task := range p.Tasks {
		if !projectTaskID(task.TodoID) || task.Skipped {
			continue
		}
		card := cards[task.TodoID]
		if card == nil {
			continue
		}
		next := projectAttempt{planCreated: p.CreatedAt, updated: p.UpdatedAt}
		if task.run != nil {
			next.run, next.reopen = task.run.RunEpoch, task.run.ReopenEpoch
		}
		prev := card.projectAttempt
		if n := cmp.Or(cmp.Compare(next.reopen, prev.reopen), cmp.Compare(next.run, prev.run), next.planCreated.Compare(prev.planCreated), next.updated.Compare(prev.updated)); n < 0 {
			continue
		}
		reason, _, _ := strings.Cut(task.Error, "\n")
		reason = clip(strings.TrimSpace(reason), 500)
		changed = changed || reason != card.ProjectStartError
		card.projectAttempt, card.ProjectStartError = next, reason
	}
	return changed
}

func openProjectStatus(t Todo) string {
	if !projectTaskID(t.ID) || t.DoneAt != nil || t.Cancelled() || t.SomedayUntil != nil {
		return ""
	}
	return projectStatus(t)
}

// A later linked worker, including a handoff outside task_plan, supersedes an
// earlier failed launch. The plan keeps the historical error.
func pendingProjectStartError(t Todo) string {
	if t.ProjectStartError == "" || t.DoneAt != nil || (t.ReopenedAt != nil && t.ReopenedAt.After(t.projectAttempt.updated)) {
		return ""
	}
	for _, worker := range t.Agents {
		if worker.LinkedAt.After(t.projectAttempt.updated) && worker.StartError == "" {
			return ""
		}
	}
	return t.ProjectStartError
}

func projectStatus(t Todo) string {
	if t.DoneAt != nil {
		return "done"
	}
	status := "ready"
	for _, a := range t.Agents {
		if !a.active() {
			continue
		}
		i := recorderIndex(t.Recorders, a.MachineID, a.SessionID)
		if i < 0 || t.Recorders[i].State == "working" {
			return "working"
		}
		if t.Recorders[i].State == "blocked" {
			status = "blocked"
		} else if t.Recorders[i].State == "summarizing" && status != "blocked" {
			status = "summarizing"
		} else if status == "ready" {
			status = "delivered"
		}
	}
	if pendingProjectStartError(t) != "" {
		return "start_failed"
	}
	return status
}
