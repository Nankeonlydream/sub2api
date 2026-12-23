//go:build unit

package service

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/pkg/ctxkey"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

// Exercise the actual HTTP request after Codex history handling and an SSE
// response, including cases where prompt caching pins an older top-level effort.
func TestGPT63CodexStreamEffort(t *testing.T) {
	for _, tc := range []struct{ name, reasoning, update, want string }{
		{"medium", `{"effort":"medium"}`, "", "medium"},
		{"high", `{"effort":"high"}`, "", "high"},
		{"max", `{"effort":"max"}`, "", "max"},
		{"persistent", `{"effort":"disabled","context":"all_turns"}`, "", "persistent"},
		{"public", `{"effort":"low","experimental":{"persistent":{"deadline":"24h"}}}`, "", "persistent"},
		{"enter", `{"effort":"low"}`, "disabled", "persistent"},
		{"leave", `{"effort":"disabled"}`, "high", "high"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			update := ""
			if tc.update != "" {
				update = fmt.Sprintf(`,{"type":"configuration_update","reasoning":{"effort":%q}}`, tc.update)
			}
			body := []byte(fmt.Sprintf(`{"model":"gpt-6.3-astra","store":false,"stream":true,"reasoning":%s,"input":[{"type":"reasoning","encrypted_content":"opaque","summary":[]}%s,{"role":"user","content":"continue"}]}`, tc.reasoning, update))
			sse := `data: {"type":"response.completed","response":{"id":"resp_test","status":"completed","model":"gpt-6.3-astra","reasoning":{"effort":"low"},"output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"ok"}]}],"usage":{"input_tokens":1,"output_tokens":2}}}` + "\n\n"
			capture := &httpUpstreamRecorder{resp: &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"text/event-stream"}}, Body: io.NopCloser(strings.NewReader(sse))}}
			gateway := &OpenAIGatewayService{cfg: rawChatCompletionsTestConfig(), httpUpstream: capture}
			account := rawChatCompletionsTestAccount()
			account.Extra = map[string]any{"openai_responses_mode": "force_responses"}
			original := append([]byte(nil), body...)
			space := strings.TrimSuffix(gpt63ReplaySpace, "}") + "," + replayMetadata + "}"
			block := space + "," + replayReasoning + `,{"type":"message","role":"assistant","content":[{"type":"output_text","text":"ok"}]},`
			input := strings.Repeat(block, 11)
			body = []byte(strings.Replace(string(original), `"input":[`, `"input":[`+input, 1))
			request := adaptiveProtocolTestContext("/v1/responses", body)
			request.Request.Header.Set("User-Agent", "Codex Desktop/1.0")
			SetOpenAIClientTransport(request, OpenAIClientTransportHTTP)
			ctx := WithRequestedReasoningEffort(context.Background(), tc.want)
			result, err := gateway.Forward(ctx, request, account, body)
			require.NoError(t, err)
			require.Len(t, capture.requests, 1)
			require.Equal(t, "/v1/responses", capture.lastReq.URL.Path)
			expectedReasoning := tc.reasoning
			if tc.name == "public" {
				expectedReasoning = `{"effort":"xhigh"}`
			} else {
				expectedReasoning = strings.Replace(expectedReasoning, `"disabled"`, `"xhigh"`, 1)
			}
			require.JSONEq(t, expectedReasoning, gjson.GetBytes(capture.lastBody, "reasoning").Raw)
			expected := strings.ReplaceAll(gjson.GetBytes(body, "input").Raw, space+",", "")
			expected = strings.ReplaceAll(expected, `"effort":"disabled"`, `"effort":"xhigh"`)
			require.JSONEq(t, expected, gjson.GetBytes(capture.lastBody, "input").Raw)
			forwarded := tc.want
			if forwarded == "persistent" {
				forwarded = "xhigh"
			}
			require.Equal(t, ctxkey.GPT63StreamObservation{Requested: tc.want, Forwarded: forwarded, Echo: "low", ReplayCleaned: true, RequestBytes: int64(len(capture.lastBody)), InputTokens: 1}, request.MustGet(ctxkey.GPT63StreamKey))
			require.Equal(t, tc.want, *CanonicalRequestedReasoningEffort(body, "gpt-6.3-astra"))
			require.NotNil(t, result.ReasoningEffort)
			require.Equal(t, forwarded, *result.ReasoningEffort)
			require.Equal(t, "gpt-6.3-astra", result.UpstreamResponseModel)
		})
	}
}

const replayMetadata = `"internal_chat_message_metadata_passthrough":{"turn_id":"be13e430-40ce-476b-ab07-78652025d953","content_item_kinds":["unknown"]}`
const replayReasoning = `{"type":"reasoning","summary":[{"type":"summary_text","text":"summary"}],"encrypted_content":"opaque",` + replayMetadata + `}`

func TestGPT63DesktopReplay(t *testing.T) {
	space := strings.TrimSuffix(gpt63ReplaySpace, "}") + "," + replayMetadata + "}"
	call := `{"type":"custom_tool_call","status":"completed","call_id":"call_a","name":"draw","input":"test"}`
	msg := `{"type":"message","role":"assistant","status":"completed","phase":"commentary","content":[{"type":"output_text","text":"ok"}]}`
	for _, next := range []string{call, msg, replayReasoning + "," + call, replayReasoning + "," + msg} {
		for _, placeholder := range []string{space, gpt63ReplaySpace} {
			body := []byte(`{"store":false,"input":[` + placeholder + "," + next + `]}`)
			got, changed := cleanGPT63Replay(body)
			require.True(t, changed)
			require.Equal(t, `{"store":false,"input":[`+next+`]}`, string(got))
			_, again := cleanGPT63Replay(got)
			require.False(t, again)
		}
	}
	raw := `{"store":false,"input":[` + space + "," + replayReasoning + "," + call + `]}`
	for _, pair := range [][2]string{
		{"unknown", "text"}, {`["unknown"]`, `["unknown","text"]`}, {"be13e430", "invalid"},
		{`"turn_id":`, `"extra":true,"turn_id":`}, {`"turn_id":`, `"turn_id":"duplicate","turn_id":`},
		{`"status":`, `"phase":"final_answer","status":`}, {"opaque", ""},
		{replayReasoning, replayReasoning + "," + replayReasoning}, {replayReasoning, `{"type":"configuration_update"}`},
		{call, `{"type":"message","role":"user","content":"hello"}`}, {call, `{"type":"agent_message"}`},
		{call, strings.Replace(call, "completed", "in_progress", 1)}, {call, `{"type":"function_call"}`},
		{call, `{"type":"compaction"}`}, {"," + call, ""},
	} {
		body := []byte(strings.Replace(raw, pair[0], pair[1], 1))
		got, changed := cleanGPT63Replay(body)
		require.False(t, changed, pair)
		require.Equal(t, body, got)
	}
}

func TestGPT63TerminalEffort(t *testing.T) {
	for _, tc := range []struct {
		response, want string
		persistent     bool
	}{
		{`{}`, "missing", false},
		{`{"output":[{"reasoning":{"effort":"low"}}]}`, "missing", false},
		{`{"reasoning":{"effort":"arbitrary data"}}`, "unknown", false},
		{`{"reasoning":{"effort":{}}}`, "unknown", false},
		{`{"reasoning":{"effort":"medium"}}`, "medium", false},
		{`{"reasoning":{"effort":"disabled"}}`, "persistent", true},
		{`{"reasoning":{"effort":"low","experimental":{"persistent":{}}}}`, "low", true},
	} {
		got, persistent := gpt63TerminalEffort([]byte(`{"response":` + tc.response + `}`))
		require.Equal(t, tc.want, got)
		require.Equal(t, tc.persistent, persistent)
	}
}
