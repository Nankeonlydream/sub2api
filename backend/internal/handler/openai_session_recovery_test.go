//go:build unit

package handler

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

const recoveryTranscript = `{"model":"gpt-6.3-astra","stream":true,"input":[{"role":"user","content":"start"},{"role":"assistant","content":"earlier"},{"role":"user","content":"continue"}]}`

func recoveryStream(terminal string) *http.Response {
	wire := "event: response.output_text.delta\ndata: " + `{"type":"response.output_text.delta","delta":"partial"}` + "\n\n"
	switch terminal {
	case "completed":
		wire += "event: response.completed\ndata: " + `{"type":"response.completed","response":{"id":"resp_ok","status":"completed","output":[],"usage":{"input_tokens":2,"output_tokens":1}}}` + "\n\n"
	case "eof":
	default:
		wire += "event: response.failed\ndata: " + `{"type":"response.failed","response":{"id":"resp_failed","status":"failed","error":` + terminal + `}}` + "\n\n"
	}
	return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"text/event-stream"}}, Body: io.NopCloser(strings.NewReader(wire))}
}

func recoveryAccounts(passthrough bool) []service.Account {
	accounts := make([]service.Account, 2)
	for i := range accounts {
		accounts[i] = service.Account{ID: int64(i + 1), Priority: i, Platform: service.PlatformOpenAI, Type: service.AccountTypeAPIKey,
			Status: service.StatusActive, Schedulable: true, Credentials: map[string]any{"api_key": "fixture", "base_url": "https://api.example.test"},
			Extra: map[string]any{"openai_passthrough": passthrough}}
	}
	return accounts
}

func sendRecoveryTurn(t *testing.T, h *OpenAIGatewayHandler, body string) *httptest.ResponseRecorder {
	t.Helper()
	c, rec := newAstraProFailoverContext(t, body)
	c.Request.Header.Set("session_id", "recovery-session")
	h.Responses(c)
	return rec
}

func TestResponsesSessionRecovery(t *testing.T) {
	const serverError = `{"code":"server_error","message":"Internal server error"}`
	for _, tc := range []struct {
		name, terminal      string
		passthrough, single bool
		want                int64
	}{
		{"native", serverError, false, false, 2},
		{"passthrough", serverError, true, false, 2},
		{"native EOF", "eof", false, false, 2},
		{"passthrough EOF", "eof", true, false, 2},
		{"only one account", serverError, true, true, 1},
		{"permission denied", `{"type":"permission_error","code":"forbidden","message":"Access denied"}`, true, false, 1},
		{"policy", `{"code":"content_policy_violation","message":"Policy rejection"}`, false, false, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			up := newAstraProCapturedUpstream(recoveryStream(tc.terminal), recoveryStream(tc.terminal), recoveryStream("completed"), recoveryStream("completed"))
			accounts := recoveryAccounts(tc.passthrough)
			if tc.single {
				accounts = accounts[:1]
			}
			h := newOpenAIResponsesFailoverTestHandlerWithCache(t, up, &retryOwnerBindings{owners: map[string]int64{}}, accounts...)
			for i := 1; i <= 2; i++ {
				rec := sendRecoveryTurn(t, h, recoveryTranscript)
				require.Equal(t, 1, strings.Count(rec.Body.String(), "partial"), rec.Body.String())
				_, ids, _ := up.snapshot()
				require.Len(t, ids, i, "no replay after output")
			}
			for i := 0; i < 2; i++ {
				rec := sendRecoveryTurn(t, h, recoveryTranscript)
				require.Contains(t, rec.Body.String(), "response.completed")
			}
			_, ids, bodies := up.snapshot()
			require.Equal(t, []int64{1, 1, tc.want, tc.want}, ids)
			require.JSONEq(t, gjson.Get(recoveryTranscript, "input").Raw, gjson.GetBytes(bodies[2], "input").Raw)
		})
	}
}

func TestResponsesSessionRecoveryRepeatedRefusal(t *testing.T) {
	const refusal = `{"type":"upstream_error","code":"upstream_error","message":"Upstream access forbidden, please contact administrator"}`
	up := newAstraProCapturedUpstream(recoveryStream(refusal), recoveryStream(refusal), recoveryStream("completed"), recoveryStream("completed"))
	h := newOpenAIResponsesFailoverTestHandlerWithCache(t, up, &retryOwnerBindings{owners: map[string]int64{}}, recoveryAccounts(true)...)
	for i := 0; i < 2; i++ {
		rec := sendRecoveryTurn(t, h, recoveryTranscript)
		require.Contains(t, rec.Body.String(), "Upstream access forbidden")
		require.Equal(t, 1, strings.Count(rec.Body.String(), "partial"))
	}
	rec := sendRecoveryTurn(t, h, recoveryTranscript)
	require.Equal(t, http.StatusForbidden, rec.Code, rec.Body.String())
	require.Equal(t, "repeated_upstream_rejection", gjson.Get(rec.Body.String(), "error.code").String())
	require.NotEmpty(t, rec.Header().Get("Retry-After"))
	_, ids, _ := up.snapshot()
	require.Equal(t, []int64{1, 1}, ids)
	for _, body := range []string{strings.Replace(recoveryTranscript, "continue", "changed", -1), recoveryTranscript} {
		require.Contains(t, sendRecoveryTurn(t, h, body).Body.String(), "response.completed")
	}
	_, ids, _ = up.snapshot()
	require.Equal(t, []int64{1, 1, 1, 1}, ids)
}
