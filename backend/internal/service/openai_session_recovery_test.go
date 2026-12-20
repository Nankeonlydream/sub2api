//go:build unit

package service

import (
	"context"
	"crypto/sha256"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

func TestSessionRecoveryClassification(t *testing.T) {
	for _, tc := range []struct {
		raw  string
		want sessionStreamFailure
	}{
		{`{"code":"upstream_error","message":"Upstream access forbidden, please contact administrator"}`, sessionStreamRejected},
		{`{"code":"server_error","message":"Internal error"}`, sessionStreamInterrupted},
		{`{"type":"upstream_error","status":503}`, sessionStreamInterrupted},
		{`{"type":"upstream_error","message":"unknown"}`, 0},
		{`{"code":"server_error","status_code":403}`, 0},
		{`{"code":"server_error","status":429}`, 0},
		{`{"code":"server_error","message":"Access denied"}`, 0},
		{`{"code":"server_error","message":"Not authorized for this model"}`, 0},
		{`{"code":"server_error","type":"permission_error"}`, 0},
		{`{"code":"server_error","code":"permission_denied"}`, 0},
		{`{"code":"content_policy_violation","status":500}`, 0},
		{`{"code":"cyber_policy","type":"server_error"}`, 0},
		{`{"code":"invalid_encrypted_content","type":"server_error"}`, 0},
		{`{"code":"context_length_exceeded","type":"server_error"}`, 0},
		{`{"code":"previous_response_not_found","status":502}`, 0},
		{`{"code":"invalid_api_key","status":503}`, 0},
	} {
		payload := []byte(`{"type":"response.failed","response":{"error":` + tc.raw + `}}`)
		require.Equal(t, tc.want, classifySessionStreamFailure(payload, extractOpenAISSEErrorMessage(payload)), tc.raw)
	}
}

func TestSessionRecoveryWindows(t *testing.T) {
	var cache openAISessionRecovery
	key := sessionRecoveryKey{keyID: 1}
	now := time.Unix(1000, 0)
	fail := sessionFailureRecord{kind: sessionStreamInterrupted, accountID: 42}
	cache.observe(key, fail, now)
	require.False(t, cache.lookup(key, now).repeated)
	now = now.Add(sessionFailureWindow)
	cache.observe(key, fail, now)
	require.False(t, cache.lookup(key, now).repeated)
	fail.accountID++
	cache.observe(key, fail, now)
	require.False(t, cache.lookup(key, now).repeated)
	cache.observe(key, fail, now)
	require.True(t, cache.lookup(key, now).repeated)
	now = now.Add(sessionRecoveryWindow)
	require.Zero(t, cache.lookup(key, now))
	fail.kind = sessionStreamRejected
	fail.bodyHash = sha256.Sum256([]byte("first"))
	cache.observe(key, fail, now)
	fail.bodyHash = sha256.Sum256([]byte("new message"))
	cache.observe(key, fail, now)
	require.False(t, cache.lookup(key, now).repeated)
	cache.observe(key, fail, now)
	require.True(t, cache.lookup(key, now).repeated)
	require.Zero(t, cache.lookup(key, now.Add(sessionDuplicatePause)))
}

func TestSessionRecoveryIsolationAndReset(t *testing.T) {
	s := &OpenAIGatewayService{cfg: &config.Config{}}
	group, other := int64(10), int64(11)
	key := &APIKey{ID: 5, GroupID: &group}
	account := &Account{ID: 9, Platform: PlatformOpenAI}
	c, body := newCyberBlockTestCtx(map[string]string{"session_id": "same"}, `{"input":"hello"}`)
	PreserveOpenAIWSHandshakeClientSource(c, body)
	prepare := func() OpenAISessionRecoveryTurn {
		return s.PrepareResponsesSessionRecovery(c, key, body, body, "model")
	}
	failure := errors.New("stream failed")
	c.Set(sessionStreamFailureKey, sessionStreamInterrupted)
	prepare().Observe(c, account, body, nil, failure)
	prepare().Observe(c, account, body, nil, context.Canceled)
	require.Zero(t, prepare().AvoidAccountID)
	prepare().Observe(c, account, body, nil, failure)
	require.Equal(t, account.ID, prepare().AvoidAccountID)
	require.Zero(t, s.PrepareResponsesSessionRecovery(c, key, body, body, "other").AvoidAccountID)
	require.Zero(t, s.PrepareResponsesSessionRecovery(c, &APIKey{ID: 6, GroupID: &group}, body, body, "model").AvoidAccountID)
	require.Zero(t, s.PrepareResponsesSessionRecovery(c, &APIKey{ID: 5, GroupID: &other}, body, body, "model").AvoidAccountID)
	c.Request.Header.Set("session_id", "different")
	require.Zero(t, prepare().AvoidAccountID)
	c.Request.Header.Del("session_id")
	require.Nil(t, prepare().state)
	c.Request.Header.Set("thread_id", "same")
	require.Zero(t, prepare().AvoidAccountID)
	c.Request.Header.Del("thread_id")
	c.Request.Header.Set("session_id", "same")
	conflict := []byte(`{"input":"hello","client_metadata":{"session_id":"different"}}`)
	require.Nil(t, s.PrepareResponsesSessionRecovery(c, key, conflict, conflict, "model").state)
	prepare().Observe(c, account, body, &OpenAIForwardResult{}, nil)
	require.Zero(t, prepare().AvoidAccountID)
	prepare().Observe(c, account, body, nil, failure)
	require.Zero(t, prepare().AvoidAccountID)
	MarkOpsCyberPolicy(c, CyberPolicyMark{})
	prepare().Observe(c, account, body, nil, failure)
	require.Zero(t, prepare().AvoidAccountID)
}

func TestSessionRecoveryDoesNotMoveOwnedHistory(t *testing.T) {
	s := &OpenAIGatewayService{cfg: &config.Config{}}
	group := int64(12)
	key := &APIKey{ID: 7, GroupID: &group}
	headers := map[string]string{"session_id": "session"}
	c, body := newCyberBlockTestCtx(headers, `{"input":"continue"}`)
	PreserveOpenAIWSHandshakeClientSource(c, body)
	prepare := func() OpenAISessionRecoveryTurn { return s.PrepareResponsesSessionRecovery(c, key, body, body, "m") }
	turn := prepare()
	for range 2 {
		s.sessionRecovery.observe(turn.key, sessionFailureRecord{accountID: 42, kind: sessionStreamInterrupted}, time.Now())
	}
	require.EqualValues(t, 42, prepare().AvoidAccountID)
	for _, raw := range []string{
		`{"input":"continue","previous_response_id":"resp_old"}`,
		`{"input":"continue","conversation":"conv_1"}`,
		`{"input":[{"type":"reasoning","encrypted_content":"opaque"}]}`,
		`{"input":[{"type":"compaction","encrypted_content":"opaque"}]}`,
		`{"input":[{"type":"function_call_output","call_id":"orphan","output":"x"}]}`,
		`{"input":[{"role":"user","content":[{"type":"input_file","file_id":"file_one"}]}]}`,
	} {
		original, rawBytes := newCyberBlockTestCtx(headers, raw)
		PreserveOpenAIWSHandshakeClientSource(original, rawBytes)
		require.Zero(t, s.PrepareResponsesSessionRecovery(original, key, rawBytes, body, "m").AvoidAccountID, raw)
		require.Zero(t, s.PrepareResponsesSessionRecovery(c, key, body, rawBytes, "m").AvoidAccountID, raw)
	}
	s.cfg.Gateway.OpenAIScheduler.StrictSessionAffinityGroupIDs = []int64{group}
	require.Zero(t, prepare().AvoidAccountID)
	s.cfg.Gateway.OpenAIScheduler.StrictSessionAffinityGroupIDs = nil
	c.Request.Header.Set(openAICodexTurnStateHeader, "opaque")
	require.Zero(t, prepare().AvoidAccountID)
	c.Request.Header.Del(openAICodexTurnStateHeader)
	ctx := c.Request.Context()
	for _, pinned := range []context.Context{
		context.WithValue(ctx, openAIEncryptedReasoningAffinityKey{}, true),
		context.WithValue(ctx, openAIAgentRecoveryContextKey{}, &openAIAgentRecoveryRequest{conflict: true}),
		context.WithValue(ctx, openAIGuardianParentAffinityContextKey{}, openAIGuardianParentAffinity{currentSessionHash: "parent"}),
		WithCompositeCandidatePlatforms(ctx, []string{PlatformOpenAI, PlatformGrok}),
	} {
		c.Request = c.Request.WithContext(pinned)
		require.Zero(t, prepare().AvoidAccountID)
	}
}

func TestSessionRecoveryConcurrentBound(t *testing.T) {
	var cache openAISessionRecovery
	var wg sync.WaitGroup
	for worker := range 8 {
		wg.Go(func() {
			for n := range 1024 {
				key := sessionRecoveryKey{keyID: int64(n*8 + worker)}
				cache.observe(key, sessionFailureRecord{accountID: 2, kind: sessionStreamInterrupted}, time.Now())
				cache.lookup(key, time.Now())
			}
		})
	}
	wg.Wait()
	require.Len(t, cache.records, sessionRecoveryLimit)
}
