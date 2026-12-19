//go:build unit

package service

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestChatBridgeGatewaySpace(t *testing.T) {
	gin.SetMode(gin.TestMode)
	const model = "gpt-6.3-astra"
	frame := func(s string) string { return "data: " + s + "\n\n" }
	created := frame(`{"type":"response.created","response":{"id":"resp_gateway_space_sample","model":"gpt-6.3-astra"}}`)
	failed := frame(`{"type":"response.failed","response":{"id":"resp_gateway_space_sample","status":"failed","error":{"code":"upstream_error","type":"upstream_error","message":"Upstream request failed"},"output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":" "}]}]}}`)
	space := frame(`{"type":"response.output_text.delta","delta":" "}`)
	answer := frame(`{"type":"response.output_text.delta","delta":"answer"}`)
	tool := frame(`{"type":"response.output_item.added","output_index":0,"item":{"type":"function_call","id":"fc_1","call_id":"call_1","name":"lookup"}}`)
	completed := frame(`{"type":"response.completed","response":{"status":"completed","usage":{"input_tokens":3,"output_tokens":1}}}`)
	for _, size := range []int{3493, 256 * 1024} {
		for _, k := range []int{0, 1} {
			for _, tc := range []struct {
				name, body     string
				retry, success bool
			}{
				{"gateway", created + space + failed, true, false},
				{"message-frame", created + frame(`{"type":"response.output_item.added","item":{"type":"message","role":"assistant","content":[]}}`) + frame(`{"type":"response.content_part.added","part":{"type":"output_text","text":""}}`) + space + frame(`{"type":"response.output_text.done","text":" "}`) + failed, true, false},
				{"refusal", created + space + frame(`{"type":"response.refusal.delta","delta":"refused"}`) + failed, false, false},
				{"server-tool", created + space + frame(`{"type":"response.output_item.added","item":{"type":"web_search_call"}}`) + failed, false, false},
				{"hidden-usage", created + space + frame(`{"type":"response.in_progress","response":{"usage":{"input_tokens":3}}}`) + failed, false, false},
				{"invalid-frame", created + space + frame(`{bad`) + failed, false, false},
				{"unexpected-event", created + space + frame(`{"type":"unknown"}`) + failed, false, false},
				{"normal-id", strings.ReplaceAll(created+space+failed, "resp_gateway_space_sample", "resp_normal"), false, false},
				{"other-failure", created + space + strings.ReplaceAll(failed, "upstream_error", "invalid_request_error"), false, false},
				{"billed", created + space + strings.Replace(failed, `"status":"failed"`, `"status":"failed","usage":{"input_tokens":3,"output_tokens":1}`, 1), false, false},
				{"mismatch", created + space + strings.Replace(failed, "sample", "other", 1), false, false},
				{"tool", created + space + tool + failed, false, false},
				{"text", created + space + answer + failed, false, false},
				{"second-space", created + space + space + failed, false, false},
				{"reasoning", created + space + frame(`{"type":"response.reasoning_summary_text.delta","delta":"test"}`) + failed, false, false},
				{"success", created + space + answer + completed, false, true},
				{"space-only-success", created + space + completed, false, true},
			} {
				t.Run(fmt.Sprintf("%s/size=%d/keepalive=%d", tc.name, size, k), func(t *testing.T) {
					rec := httptest.NewRecorder()
					c, _ := gin.CreateTestContext(rec)
					c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
					resp := &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(tc.body))}
					cfg := &config.Config{}
					cfg.Gateway.StreamKeepaliveInterval = k
					svc := &OpenAIGatewayService{cfg: cfg}
					result, err := svc.handleChatStreamingResponse(resp, c, &Account{ID: 1, Platform: PlatformOpenAI, Type: AccountTypeAPIKey}, model, model, model, time.Now(), size)
					var retry *UpstreamFailoverError
					require.Equal(t, tc.retry, errors.As(err, &retry))
					require.Equal(t, !tc.retry, c.Writer.Written())
					if tc.success {
						require.NoError(t, err)
						require.Equal(t, 1, strings.Count(rec.Body.String(), `"content":" "`))
						require.Equal(t, 1, strings.Count(rec.Body.String(), "[DONE]"))
						if tc.name == "success" {
							require.Greater(t, strings.Index(rec.Body.String(), `"content":"answer"`), strings.Index(rec.Body.String(), `"content":" "`))
						}
					} else {
						require.Error(t, err)
					}
					if tc.retry {
						require.Nil(t, result)
						require.Empty(t, rec.Body.String())
						require.Empty(t, GetOpsStreamErrors(c))
					}
					if tc.name == "billed" {
						require.Equal(t, 3, result.Usage.InputTokens)
						require.Equal(t, 1, result.Usage.OutputTokens)
					}
				})
			}
		}
	}
}
