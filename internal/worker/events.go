package worker

import (
	"encoding/json"
	"errors"
	"io"

	"github.com/cloudwego/eino/adk"
	"github.com/cloudwego/eino/schema"

	"github.com/PheromoneAI/pheromoneai/internal/streambridge"
)

// eventSink is the minimal surface the converter needs to emit events: push one
// (eventType, payload) and let the caller Publish it. Declared here so the
// converter is unit-testable without a real Publisher.
type eventSink func(eventType string, payload []byte)

// eventConverter turns eino AgentEvents into streambridge event payloads,
// maintaining the per-run monotonic seq counter. The runner owns one converter
// per Execute call and feeds it each AgentEvent from the AsyncIterator.
//
// Mapping (per the worker-eino spec, adapted to eino's real single-event-type
// API — eino has no MessageEvent/ThinkingEvent/... types; one AgentEvent is
// distinguished by Output/Action/Err):
//
//	event.Err != nil                          → error
//	event.Action.Interrupted != nil           → interrupt
//	event.Output.MessageOutput:
//	  mv.Role == schema.Tool                  → tool_result (mv.ToolName)
//	  mv.Role == schema.Assistant, streaming  → drain MessageStream: token (Content
//	                                            delta) / thinking (ReasoningContent) /
//	                                            tool_call (ToolCalls)
//	  mv.Role == schema.Assistant, non-stream → one token (Content) + tool_call
//
// The terminal `end` event is NOT produced here — the runner constructs it
// (with output/usage/duration) after the iterator closes, per the spec.
type eventConverter struct {
	seq  int64
	sink eventSink
}

func newEventConverter(sink eventSink) *eventConverter {
	return &eventConverter{sink: sink}
}

// nextSeq returns the next seq (starting at 0) and advances the counter.
func (c *eventConverter) nextSeq() int64 {
	s := c.seq
	c.seq++
	return s
}

// emit marshals payload with the seq field set and hands it to the sink.
func (c *eventConverter) emit(eventType string, payload map[string]any) {
	if payload == nil {
		payload = map[string]any{}
	}
	payload["seq"] = c.nextSeq()
	b, err := json.Marshal(payload)
	if err != nil {
		return // best-effort: a marshal failure should not crash the run
	}
	c.sink(eventType, b)
}

// convert handles one eino AgentEvent. For a streaming assistant message it
// drains the MessageStream, emitting token/thinking/tool_call events per chunk.
// A stream-drain error is surfaced as an error event (the runner then ends the
// run failed if the iterator's terminal event also carries Err).
func (c *eventConverter) convert(ev *adk.AgentEvent) {
	if ev == nil {
		return
	}
	if ev.Err != nil {
		c.emit(streambridge.EventTypeError, map[string]any{"error": ev.Err.Error()})
		return
	}
	if ev.Action != nil && ev.Action.Interrupted != nil {
		c.emit(streambridge.EventTypeInterrupt, map[string]any{
			"data": ev.Action.Interrupted.Data,
		})
		return
	}
	if ev.Output == nil || ev.Output.MessageOutput == nil {
		return
	}
	mv := ev.Output.MessageOutput
	if mv.Role == schema.Tool {
		// Tool execution result (non-streaming in eino's ReAct loop).
		content, _ := getMessageContent(mv)
		c.emit(streambridge.EventTypeToolResult, map[string]any{
			"tool":    mv.ToolName,
			"content": content,
		})
		return
	}
	// Assistant output: streaming drains chunk-by-chunk; non-streaming emits once.
	if mv.IsStreaming && mv.MessageStream != nil {
		c.drainAssistantStream(mv.MessageStream)
		return
	}
	c.emitAssistantMessage(mv.Message)
}

// drainAssistantStream consumes a streaming assistant message, emitting token
// (Content delta), thinking (ReasoningContent), and tool_call events. The stream
// reader MUST be closed; we defer Close.
func (c *eventConverter) drainAssistantStream(sr *schema.StreamReader[*schema.Message]) {
	defer sr.Close()
	for {
		chunk, err := sr.Recv()
		if errors.Is(err, io.EOF) {
			return
		}
		if err != nil {
			c.emit(streambridge.EventTypeError, map[string]any{"error": "stream_recv: " + err.Error()})
			return
		}
		if chunk == nil {
			return
		}
		c.emitAssistantMessage(chunk)
	}
}

// emitAssistantMessage emits the token/thinking/tool_call events for one
// assistant message (a full message or a stream chunk). A chunk may carry only
// a Content delta, only ReasoningContent, or only ToolCalls — each non-empty
// field produces its own event so the client sees them as they arrive.
func (c *eventConverter) emitAssistantMessage(msg *schema.Message) {
	if msg == nil {
		return
	}
	if msg.ReasoningContent != "" {
		c.emit(streambridge.EventTypeThinking, map[string]any{"delta": msg.ReasoningContent})
	}
	if msg.Content != "" {
		c.emit(streambridge.EventTypeToken, map[string]any{"delta": msg.Content})
	}
	for _, tc := range msg.ToolCalls {
		c.emit(streambridge.EventTypeToolCall, map[string]any{
			"id":   tc.ID,
			"name": tc.Function.Name,
			"args": tc.Function.Arguments,
		})
	}
}

// getMessageContent pulls the text content from a MessageVariant, handling both
// streaming and non-streaming shapes. For a tool result the variant is
// non-streaming (mv.Message holds the full result).
func getMessageContent(mv *adk.MessageVariant) (string, error) {
	if mv == nil {
		return "", nil
	}
	if mv.IsStreaming && mv.MessageStream != nil {
		// Concatenate the stream into one string for the tool_result payload.
		defer mv.MessageStream.Close()
		var sb []byte
		for {
			chunk, err := mv.MessageStream.Recv()
			if errors.Is(err, io.EOF) {
				return string(sb), nil
			}
			if err != nil {
				return "", err
			}
			if chunk != nil {
				sb = append(sb, chunk.Content...)
			}
		}
	}
	if mv.Message != nil {
		return mv.Message.Content, nil
	}
	return "", nil
}
