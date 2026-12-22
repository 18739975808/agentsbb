package runtime

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/multica-ai/multica/server/internal/devicecli/agentrun"
	"github.com/multica-ai/multica/server/internal/devicecli/envelope"
)

func newUnifiedHarness(t *testing.T) *dispatcherHarness {
	t.Helper()
	h := newDispatcherHarness(t)
	// Reconfigure the dispatcher with unified-account flags. The harness
	// builder keeps the same fakes but swaps the deps.
	deps := h.dispatch.deps
	deps.UnifiedAccount = true
	deps.MachineID = "machine-1"
	deps.AgentName = "codex"
	deps.AgentIdentity = "codex"
	deps.SelfUserID = "shared-user"
	h.dispatch = NewDispatcher(deps)
	return h
}

func unifiedUserMessage(t *testing.T, machineID, agent, sessionID, content string) InboundIMMessage {
	t.Helper()
	raw, err := envelope.UserMessage(machineID, agent, sessionID, "shared-user", content)
	if err != nil {
		t.Fatal(err)
	}
	return InboundIMMessage{
		ObjectName: "RC:TxtMsg", FromUserID: "shared-user", TargetID: "shared-user",
		ConversationType: 1, Content: raw, MessageUID: "uid-unified",
	}
}

func TestUnifiedAccountOnlyAddressedAgentRuns(t *testing.T) {
	h := newUnifiedHarness(t)
	if err := h.dispatch.Handle(context.Background(), unifiedUserMessage(t, "machine-2", "codex", "", "不是给我的")); err != nil {
		t.Fatal(err)
	}
	if h.runner.callCount() != 0 {
		t.Fatalf("wrong machine still ran the turn: %d calls", h.runner.callCount())
	}
	if err := h.dispatch.Handle(context.Background(), unifiedUserMessage(t, "machine-1", "claude", "", "也不是给我的")); err != nil {
		t.Fatal(err)
	}
	if h.runner.callCount() != 0 {
		t.Fatalf("wrong agent still ran the turn: %d calls", h.runner.callCount())
	}
	if err := h.dispatch.Handle(context.Background(), unifiedUserMessage(t, "machine-1", "codex", "", "给我的")); err != nil {
		t.Fatal(err)
	}
	if h.runner.callCount() != 1 {
		t.Fatalf("addressed agent did not run: %d calls", h.runner.callCount())
	}
}

func TestUnifiedAccountAgentReplyIsLoopGuard(t *testing.T) {
	h := newUnifiedHarness(t)
	raw, err := envelope.AgentMessage("machine-1", "codex", "s1", "shared-user", "别的 agent 的回复")
	if err != nil {
		t.Fatal(err)
	}
	msg := InboundIMMessage{
		ObjectName: "RC:TxtMsg", FromUserID: "shared-user", TargetID: "shared-user",
		ConversationType: 1, Content: raw, MessageUID: "uid-reply",
	}
	if err := h.dispatch.Handle(context.Background(), msg); err != nil {
		t.Fatal(err)
	}
	if h.runner.callCount() != 0 {
		t.Fatalf("agent reply triggered a new turn: %d calls", h.runner.callCount())
	}
}

func TestUnifiedAccountSessionIDUsedForResume(t *testing.T) {
	h := newUnifiedHarness(t)
	var gotResume string
	h.runner.fn = func(_ context.Context, opts agentrun.TurnOptions) (string, error) {
		gotResume = opts.ResumeSessionID
		return "ok", nil
	}
	if err := h.dispatch.Handle(context.Background(), unifiedUserMessage(t, "machine-1", "codex", "session-from-envelope", "继续")); err != nil {
		t.Fatal(err)
	}
	if gotResume != "session-from-envelope" {
		t.Fatalf("resume session = %q, want envelope sessionId", gotResume)
	}
}

func TestUnifiedAccountReplyCarriesRoutingEnvelope(t *testing.T) {
	h := newUnifiedHarness(t)
	h.dispatch.deps.SendStream = nil // force the text reply path
	if err := h.dispatch.Handle(context.Background(), unifiedUserMessage(t, "machine-1", "codex", "sess-1", "你好")); err != nil {
		t.Fatal(err)
	}
	last := h.lastSent(t)
	var env envelope.Envelope
	if err := json.Unmarshal([]byte(last.Content), &env); err != nil {
		t.Fatal(err)
	}
	if env.Kind != envelope.KindAgent || env.MachineID != "machine-1" || env.Agent != "codex" || env.SessionID != "sess-1" {
		t.Fatalf("reply envelope = %+v", env)
	}
	if env.TargetID != "shared-user" {
		t.Fatalf("reply targetId = %q, want shared-user", env.TargetID)
	}
}

func TestUnifiedAccountStreamFramesCarryRoutingEnvelope(t *testing.T) {
	h := newUnifiedHarness(t) // SendStream enabled by default harness
	if err := h.dispatch.Handle(context.Background(), unifiedUserMessage(t, "machine-1", "codex", "", "流式")); err != nil {
		t.Fatal(err)
	}
	frames := h.streamFrames(t)
	if len(frames) == 0 {
		t.Fatal("no stream frames emitted")
	}
	for _, frame := range frames {
		if frame["machineId"] != "machine-1" || frame["agent"] != "codex" {
			t.Fatalf("frame missing routing fields: %+v", frame)
		}
	}
}
