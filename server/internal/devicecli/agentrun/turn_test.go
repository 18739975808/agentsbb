package agentrun

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"testing"
	"time"
)

func agentTurnHelperMain() int {
	emitLine := func(s string) { fmt.Fprintln(os.Stdout, s) }
	switch os.Getenv("AGENTTURN_MODE") {
	case "raw":
		fmt.Fprint(os.Stdout, "你好")
	case "stream":
		emitLine("{\"type\":\"system\",\"subtype\":\"init\",\"session_id\":\"550e8400-e29b-41d4-a716-446655440000\"}")
		emitLine("{\"type\":\"stream_event\",\"event\":{\"type\":\"content_block_delta\",\"delta\":{\"type\":\"thinking_delta\",\"thinking\":\"思考中\"}}}")
		emitLine("{\"type\":\"stream_event\",\"event\":{\"type\":\"content_block_delta\",\"delta\":{\"type\":\"text_delta\",\"text\":\"回答\"}}}")
		emitLine("{\"type\":\"result\",\"result\":\"回答\"}")
	case "api-error":
		emitLine("{\"type\":\"stream_event\",\"event\":{\"type\":\"content_block_delta\",\"delta\":{\"type\":\"text_delta\",\"text\":\"部分\"}}}")
		emitLine("{\"type\":\"result\",\"is_error\":true,\"result\":\"API Error: 503 无可用渠道\"}")
	case "exit-error":
		fmt.Fprint(os.Stderr, "boom")
		return 7
	case "hard-partial":
		emitLine("{\"type\":\"text\",\"text\":\"部分\"}")
		time.Sleep(50 * time.Millisecond)
		fmt.Fprint(os.Stdout, strings.Repeat("x", 600))
	case "sleep":
		time.Sleep(3 * time.Second)
	case "stdin":
		data, _ := io.ReadAll(os.Stdin)
		fmt.Fprint(os.Stdout, string(data))
	case "pi-stdin":
		data, _ := io.ReadAll(os.Stdin)
		emitLine(fmt.Sprintf("{\"type\":\"message_update\",\"assistantMessageEvent\":{\"type\":\"text_delta\",\"delta\":\"got:%s\"}}", string(data)))
	case "dsh-stdin":
		data, _ := io.ReadAll(os.Stdin)
		var frame map[string]interface{}
		_ = json.Unmarshal([]byte(strings.TrimSpace(string(data))), &frame)
		prompt, _ := frame["prompt"].(string)
		emitLine(fmt.Sprintf("{\"v\":1,\"type\":\"result\",\"output\":\"dsh:%s\"}", prompt))
	default:
		return 2
	}
	return 0
}

func TestMain(m *testing.M) {
	if os.Getenv("AGENTTURN_HELPER") == "1" {
		os.Exit(agentTurnHelperMain())
	}
	os.Exit(m.Run())
}

func helperTurnOptions(mode, agentName, prompt string) TurnOptions {
	env := append(os.Environ(), "AGENTTURN_HELPER=1", "AGENTTURN_MODE="+mode)
	return TurnOptions{
		ExecPath:  os.Args[0],
		AgentName: agentName,
		Prompt:    prompt,
		Env:       env,
	}
}

func TestRunAgentTurnRawStdout(t *testing.T) {
	var chunks []string
	opts := helperTurnOptions("raw", "custom", "hi")
	opts.OnChunk = func(delta string) { chunks = append(chunks, delta) }
	out, err := RunAgentTurn(context.Background(), opts)
	if err != nil || out != "你好" {
		t.Fatalf("raw turn = %q, %v", out, err)
	}
	if strings.Join(chunks, "") != "你好" {
		t.Fatalf("raw chunks = %q", strings.Join(chunks, ""))
	}
}

func TestRunAgentTurnStreamJSONCallbacks(t *testing.T) {
	var textDeltas []string
	var reasoning []string
	var sessions []string
	opts := helperTurnOptions("stream", "claude", "hi")
	opts.OnChunk = func(delta string) { textDeltas = append(textDeltas, delta) }
	opts.OnReasoningChunk = func(chunk string) { reasoning = append(reasoning, chunk) }
	opts.OnSessionID = func(id string) { sessions = append(sessions, id) }
	out, err := RunAgentTurn(context.Background(), opts)
	if err != nil || out != "回答" {
		t.Fatalf("stream turn = %q, %v", out, err)
	}
	if strings.Join(textDeltas, "") != "回答" {
		t.Fatalf("text deltas = %q", textDeltas)
	}
	if strings.Join(reasoning, "") != "思考中" {
		t.Fatalf("reasoning = %q", reasoning)
	}
	if len(sessions) != 1 || sessions[0] != "550e8400-e29b-41d4-a716-446655440000" {
		t.Fatalf("sessions = %v", sessions)
	}
}

func TestRunAgentTurnAPIErrorKeepsPartialText(t *testing.T) {
	var chunks []string
	opts := helperTurnOptions("api-error", "claude", "hi")
	opts.OnChunk = func(delta string) { chunks = append(chunks, delta) }
	_, err := RunAgentTurn(context.Background(), opts)
	var incomplete *TurnIncompleteError
	if !errors.As(err, &incomplete) {
		t.Fatalf("error = %v, want TurnIncompleteError", err)
	}
	if incomplete.Code != TurnAPIErrorCode || incomplete.PartialText != "部分" ||
		!strings.Contains(incomplete.Message, "API Error: 503") {
		t.Fatalf("incomplete = %+v", incomplete)
	}
	if strings.Join(chunks, "") != "部分" {
		t.Fatalf("chunks = %v", chunks)
	}
}

func TestRunAgentTurnNonZeroExit(t *testing.T) {
	_, err := RunAgentTurn(context.Background(), helperTurnOptions("exit-error", "claude", "hi"))
	if err == nil || !strings.Contains(err.Error(), "code 7") || !strings.Contains(err.Error(), "boom") {
		t.Fatalf("exit error = %v", err)
	}
}

func TestRunAgentTurnHardLimitKeepsStreamedPartialOnly(t *testing.T) {
	var chunks []string
	opts := helperTurnOptions("hard-partial", "claude", "hi")
	opts.HardOutputBytes = 100
	opts.OnChunk = func(delta string) { chunks = append(chunks, delta) }
	_, err := RunAgentTurn(context.Background(), opts)
	var incomplete *TurnIncompleteError
	if !errors.As(err, &incomplete) {
		t.Fatalf("error = %v, want TurnIncompleteError", err)
	}
	if incomplete.Code != TurnOutputTruncatedCode || incomplete.PartialText != "部分" {
		t.Fatalf("incomplete = %+v", incomplete)
	}
	if strings.Join(chunks, "") != "部分" {
		t.Fatalf("chunks = %v", chunks)
	}
}

func TestRunAgentTurnTimeoutAndAbort(t *testing.T) {
	opts := helperTurnOptions("sleep", "claude", "hi")
	opts.Timeout = 100 * time.Millisecond
	start := time.Now()
	_, err := RunAgentTurn(context.Background(), opts)
	if err == nil || !strings.Contains(err.Error(), "agent turn timeout after 100ms") {
		t.Fatalf("timeout error = %v", err)
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("timeout took %s", elapsed)
	}

	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(50 * time.Millisecond)
		cancel()
	}()
	_, err = RunAgentTurn(ctx, helperTurnOptions("sleep", "claude", "hi"))
	if !errors.Is(err, ErrTurnAborted) {
		t.Fatalf("abort error = %v", err)
	}
}

func TestRunAgentTurnStdinFallbackAndSpecialAgents(t *testing.T) {
	var chunks []string
	opts := helperTurnOptions("stdin", "custom", "from-stdin")
	opts.OnChunk = func(delta string) { chunks = append(chunks, delta) }
	out, err := RunAgentTurn(context.Background(), opts)
	if err != nil || out != "from-stdin" || strings.Join(chunks, "") != "from-stdin" {
		t.Fatalf("stdin fallback = %q chunks=%v err=%v", out, chunks, err)
	}

	opts = helperTurnOptions("pi-stdin", "pi", "pi-prompt")
	opts.OnChunk = func(delta string) { chunks = append(chunks, delta) }
	chunks = nil
	out, err = RunAgentTurn(context.Background(), opts)
	if err != nil || out != "got:pi-prompt" || strings.Join(chunks, "") != "got:pi-prompt" {
		t.Fatalf("pi stdin = %q chunks=%v err=%v", out, chunks, err)
	}

	opts = helperTurnOptions("dsh-stdin", "dsh", "dsh-prompt")
	out, err = RunAgentTurn(context.Background(), opts)
	if err != nil || out != "dsh:dsh-prompt" {
		t.Fatalf("dsh stdin protocol = %q err=%v", out, err)
	}
}
