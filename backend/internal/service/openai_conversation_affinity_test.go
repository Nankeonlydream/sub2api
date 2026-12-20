//go:build unit

package service

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestCodexConversationAffinityStableAcrossTransportSessions(t *testing.T) {
	group := int64(947301)
	cache := &schedulerTestGatewayCache{sessionBindings: map[string]int64{}}
	svc := &OpenAIGatewayService{cfg: &config.Config{}, cache: cache}
	raw := `{"model":"gpt-6.3-astra","input":[{"role":"user","content":"first turn"}],"stream":true}`
	makeRequest := func(session, input string) (*gin.Context, []byte) {
		body := strings.Replace(raw, "first turn", input, 1)
		c, original := newCyberBlockTestCtx(map[string]string{
			"User-Agent": "Codex Desktop/0.179.0", "session_id": session, "thread_id": "thread-stable",
		}, body)
		PreserveOpenAIWSHandshakeClientSource(c, original)
		return c, original
	}
	apiKey := &APIKey{ID: 947302, GroupID: &group}
	c, body := makeRequest("transport-a", "first turn")
	first := svc.PrepareConversationAffinity(c, apiKey, body, "gpt-6.3-astra")
	require.NotEmpty(t, first.binding)
	require.NotEmpty(t, first.promptKey)
	firstCtx := first.SelectionContext(c.Request.Context())
	require.Zero(t, conversationPreferredAccount(firstCtx, &group, 0))
	SetActualOpenAIUpstreamEndpoint(c, openAIResponsesUpstreamEndpoint)
	svc.RememberConversationAccount(c, first, &Account{ID: 947399, Platform: PlatformOpenAI, Type: AccountTypeAPIKey}, &OpenAIForwardResult{})
	require.EqualValues(t, 947399, cache.sessionBindings[svc.openAISessionCacheKey(first.binding)])

	c2, body2 := makeRequest("transport-b", "second turn")
	second := svc.PrepareConversationAffinity(c2, apiKey, body2, "gpt-6.3-astra")
	require.Equal(t, first.binding, second.binding)
	require.Equal(t, first.promptKey, second.promptKey)
	preferredCtx := second.SelectionContext(c2.Request.Context())
	require.EqualValues(t, 947399, conversationPreferredAccount(preferredCtx, &group, 1))
	otherGroup := group + 1
	require.EqualValues(t, 1, conversationPreferredAccount(preferredCtx, &otherGroup, 1), "preference must not cross group boundaries")
	ordinarySession := "ordinary-session"
	preferredCtx = withOpenAIStickyBindingSnapshot(preferredCtx, &group, ordinarySession, 12, true)
	require.True(t, conversationPreferenceDiffers(preferredCtx, &group, ordinarySession), "a different successful account must not erase the pre-selection sticky snapshot")
}

func TestCodexConversationAffinitySkipsUnsafeOrExplicitRequests(t *testing.T) {
	group := int64(947311)
	svc := &OpenAIGatewayService{cfg: &config.Config{}, cache: &schedulerTestGatewayCache{sessionBindings: map[string]int64{}}}
	apiKey := &APIKey{ID: 947312, GroupID: &group}
	for _, tc := range []struct {
		name, body  string
		wantBinding bool
	}{
		{"client key", `{"model":"gpt-6.3-astra","input":"hello","prompt_cache_key":"client-key"}`, true},
		{"provider pointer", `{"model":"gpt-6.3-astra","input":"hello","previous_response_id":"resp_old"}`, false},
		{"provider tool", `{"model":"gpt-6.3-astra","input":"hello","tools":[{"type":"file_search"}]}`, false},
		{"opaque history", `{"model":"gpt-6.3-astra","input":[{"type":"reasoning","encrypted_content":"opaque"}]}`, false},
		{"missing identity", `{"model":"gpt-6.3-astra","input":"hello"}`, false},
		{"duplicate body key", `{"model":"gpt-6.3-astra","input":"hello","input":"again"}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			headers := map[string]string{"User-Agent": "Codex Desktop/0.179.0"}
			if tc.name != "missing identity" {
				headers["thread_id"] = "thread-stable"
			}
			c, body := newCyberBlockTestCtx(headers, tc.body)
			PreserveOpenAIWSHandshakeClientSource(c, body)
			affinity := svc.PrepareConversationAffinity(c, apiKey, body, "gpt-6.3-astra")
			require.Empty(t, affinity.promptKey)
			if tc.wantBinding {
				require.NotEmpty(t, affinity.binding)
			} else {
				require.Empty(t, affinity.binding)
			}
		})
	}
}

func TestCodexConversationAffinityKeyScopeAndExplicitCacheKey(t *testing.T) {
	group := int64(947321)
	svc := &OpenAIGatewayService{cfg: &config.Config{}, cache: &schedulerTestGatewayCache{sessionBindings: map[string]int64{}}}
	body := `{"model":"gpt-6.3-astra","input":"hello"}`
	c, raw := newCyberBlockTestCtx(map[string]string{"User-Agent": "Codex Desktop/0.179.0", "thread_id": "thread-secret"}, body)
	PreserveOpenAIWSHandshakeClientSource(c, raw)
	key := &APIKey{ID: 947322, GroupID: &group}
	a := svc.PrepareConversationAffinity(c, key, raw, "gpt-6.3-astra")
	require.NotContains(t, a.promptKey, "thread-secret")
	require.LessOrEqual(t, len(a.promptKey), 64)
	require.NotEmpty(t, a.binding)
	otherKey := &APIKey{ID: key.ID + 1, GroupID: &group}
	require.NotEqual(t, a.promptKey, svc.PrepareConversationAffinity(c, otherKey, raw, "gpt-6.3-astra").promptKey)

	ctx := context.WithValue(context.Background(), conversationPromptKey{}, a.promptKey)
	account := &Account{Platform: PlatformOpenAI, Type: AccountTypeAPIKey}
	patched, generated := addConversationPromptKey(ctx, account, "gpt-6.3-astra", []byte(body))
	require.Equal(t, a.promptKey, generated)
	require.Equal(t, a.promptKey, gjson.GetBytes(patched, "prompt_cache_key").String())
	preserved, generated := addConversationPromptKey(ctx, account, "gpt-6.3-astra", []byte(`{"model":"gpt-6.3-astra","input":"hello","prompt_cache_key":"caller"}`))
	require.Empty(t, generated)
	require.Equal(t, "caller", gjson.GetBytes(preserved, "prompt_cache_key").String())
}

func TestConversationGeneratedPromptKeyRejectionOnly(t *testing.T) {
	reject := []byte(`{"error":{"code":"unsupported_parameter","param":"prompt_cache_key","message":"unsupported parameter: prompt_cache_key"}}`)
	require.True(t, rejectedConversationPromptKey(400, reject))
	require.False(t, rejectedConversationPromptKey(400, []byte(`{"error":{"code":"unsupported_parameter","param":"prompt_cache_key"}} {}`)))
	require.False(t, rejectedConversationPromptKey(500, reject))
	require.False(t, rejectedConversationPromptKey(400, []byte(`{"error":{"code":"unsupported_parameter","param":"prompt_cache_key","message":"unsupported parameter: max_output_tokens"}}`)))
	require.Empty(t, openAIResponsesRejectedParamFromMessage("unsupported parameter: prompt_cache_key"), "client-supplied cache keys must not enter the generic field-removal retry")
}

func TestForwardUsesGeneratedConversationPromptKeyAndRetriesItsExplicitRejection(t *testing.T) {
	gin.SetMode(gin.TestMode)
	group := int64(947331)
	apiKey := &APIKey{ID: 947332, GroupID: &group}
	body := []byte(`{"model":"gpt-6.3-astra","stream":false,"input":"hello"}`)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/openai/v1/responses", nil)
	c.Request.Header.Set("User-Agent", "Codex Desktop/0.179.0")
	c.Request.Header.Set("thread_id", "thread-forward-test")
	PreserveOpenAIWSHandshakeClientSource(c, body)
	svc := &OpenAIGatewayService{cfg: &config.Config{}, cache: &schedulerTestGatewayCache{sessionBindings: map[string]int64{}}}
	affinity := svc.PrepareConversationAffinity(c, apiKey, body, "gpt-6.3-astra")
	require.NotEmpty(t, affinity.promptKey)

	reject := &http.Response{StatusCode: http.StatusBadRequest, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(strings.NewReader(`{"error":{"code":"unsupported_parameter","param":"prompt_cache_key","message":"unsupported parameter: prompt_cache_key"}}`))}
	accept := &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(strings.NewReader(`{"usage":{"input_tokens":3,"output_tokens":2}}`))}
	upstream := &httpUpstreamRecorder{responses: []*http.Response{reject, accept}}
	cfg := &config.Config{}
	cfg.Security.URLAllowlist.Enabled = false
	cfg.Security.URLAllowlist.AllowInsecureHTTP = true
	svc.cfg = cfg
	svc.httpUpstream = upstream
	svc.openaiWSResolver = NewOpenAIWSProtocolResolver(cfg)
	forwardCtx := affinity.ForwardContext(c.Request.Context())
	account := &Account{ID: 947399, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Status: StatusActive, Schedulable: true,
		Credentials: map[string]any{"api_key": "sk-test", "base_url": "https://api.openai.com"}}

	result, err := svc.Forward(forwardCtx, c, account, body)
	require.NoError(t, err)
	require.NotNil(t, result)
	require.Len(t, upstream.bodies, 2)
	require.Equal(t, affinity.promptKey, gjson.GetBytes(upstream.bodies[0], "prompt_cache_key").String())
	require.False(t, gjson.GetBytes(upstream.bodies[1], "prompt_cache_key").Exists())
}
