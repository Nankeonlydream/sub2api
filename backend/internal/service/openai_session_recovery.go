package service

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

const (
	sessionFailureWindow    = 5 * time.Minute
	sessionRecoveryWindow   = 2 * time.Minute
	sessionDuplicatePause   = 30 * time.Second
	sessionRecoveryLimit    = 4096
	sessionStreamFailureKey = "openai.responses.session_stream_failure"
)

type sessionStreamFailure uint8

const (
	sessionStreamInterrupted sessionStreamFailure = iota + 1
	sessionStreamRejected
)

// Only the original error envelope can establish a transient failure. In
// particular, a relay's generic upstream_error can conceal a permission denial.
func classifySessionStreamFailure(payload []byte, message string) sessionStreamFailure {
	if !openAIEncryptedJSONUnambiguous(payload) || isOpenAIInvalidEncryptedContentSSE(payload, "response.failed") ||
		isOpenAIContextWindowError(message, payload) {
		return 0
	}
	if hit, _, _ := detectOpenAICyberPolicy(payload); hit {
		return 0
	}
	status := openAIStreamFailedEventSemanticStatus(payload, message)
	if status == http.StatusForbidden && !openAIStream403AccountFailure(payload, message) &&
		strings.EqualFold(strings.TrimSpace(message), "Upstream access forbidden, please contact administrator") {
		return sessionStreamRejected
	}
	if status != http.StatusBadGateway || !openAIStreamFailedEventShouldFailover(payload, message) ||
		(gjson.GetBytes(payload, "response.error").IsObject() && gjson.GetBytes(payload, "error").IsObject()) {
		return 0
	}
	lower := strings.ToLower(message)
	for _, marker := range []string{"permission", "forbidden", "denied", "not authorized", "policy", "safety", "moderation", "not allowed", "restricted"} {
		if strings.Contains(lower, marker) {
			return 0
		}
	}
	var transient bool
	for _, path := range openAIStreamErrorStatusPaths {
		if n := int(gjson.GetBytes(payload, path).Int()); n != 0 {
			if !isOpenAIOAuthTransientServerStatus(n) {
				return 0
			}
			transient = true
		}
	}
	for _, path := range []string{"response.error.code", "error.code", "response.error.type", "error.type", "code"} {
		switch strings.ToLower(strings.TrimSpace(gjson.GetBytes(payload, path).String())) {
		case "server_error", "internal_error":
			transient = true
		case "", "upstream_error":
		default:
			return 0
		}
	}
	if transient {
		return sessionStreamInterrupted
	}
	return 0
}

type sessionRecoveryKey struct {
	keyID, groupID  int64
	identity, model [32]byte
}

type sessionFailureRecord struct {
	accountID int64
	kind      sessionStreamFailure
	bodyHash  [32]byte
	until     time.Time
	repeated  bool
}

// Process-local, bounded and advisory. No prompts, raw identities or
// credentials are retained. Each completed HTTP request contributes at most once.
type openAISessionRecovery struct {
	mu      sync.Mutex
	records map[sessionRecoveryKey]sessionFailureRecord
}

func (s *openAISessionRecovery) lookup(key sessionRecoveryKey, now time.Time) sessionFailureRecord {
	s.mu.Lock()
	defer s.mu.Unlock()
	entry := s.records[key]
	if !now.Before(entry.until) {
		delete(s.records, key)
		return sessionFailureRecord{}
	}
	return entry
}

func (s *openAISessionRecovery) observe(key sessionRecoveryKey, next sessionFailureRecord, now time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if next.kind == 0 {
		delete(s.records, key)
		return false
	}
	if s.records == nil {
		s.records = make(map[sessionRecoveryKey]sessionFailureRecord)
	}
	prev, exists := s.records[key]
	if !exists && len(s.records) >= sessionRecoveryLimit {
		// Eviction only loses an optimization. Keep work constant under churn.
		for k := range s.records {
			delete(s.records, k)
			break
		}
	}
	next.until = now.Add(sessionFailureWindow)
	if now.Before(prev.until) && prev.accountID == next.accountID && prev.kind == next.kind && prev.bodyHash == next.bodyHash {
		next.repeated = true
		next.until = now.Add(sessionRecoveryWindow)
		if next.kind == sessionStreamRejected {
			next.until = now.Add(sessionDuplicatePause)
		}
	}
	s.records[key] = next
	return next.repeated
}

type sessionAvoidAccountKey struct{}

// OpenAISessionRecoveryTurn applies only to a new client request. It never
// resends a committed response or edits the client's history.
type OpenAISessionRecoveryTurn struct {
	state          *openAISessionRecovery
	key            sessionRecoveryKey
	AvoidAccountID int64
	PauseSeconds   int
}

func (s *OpenAIGatewayService) PrepareResponsesSessionRecovery(c *gin.Context, apiKey *APIKey, original, forward []byte, model string) OpenAISessionRecoveryTurn {
	if apiKey == nil || apiKey.ID <= 0 || apiKey.GroupID == nil || *apiKey.GroupID <= 0 {
		return OpenAISessionRecoveryTurn{}
	}
	resolved := resolveOpenAIClientSessionIdentity(c, original)
	if resolved.metadata.Status != OpenAIClientSessionIdentityResolved {
		return OpenAISessionRecoveryTurn{}
	}
	ctx := c.Request.Context()
	if media, _ := ctx.Value(mediaRouteKey{}).(*mediaRoute); openAICompositePoolActive(ctx) || media != nil && media.required != 0 {
		return OpenAISessionRecoveryTurn{}
	}
	key := sessionRecoveryKey{
		keyID: apiKey.ID, groupID: *apiKey.GroupID,
		identity: sha256.Sum256([]byte(resolved.identity.kind + "\x00" + resolved.identity.value)),
		model:    sha256.Sum256([]byte(model)),
	}
	turn := OpenAISessionRecoveryTurn{state: &s.sessionRecovery, key: key}
	now := time.Now()
	prev := turn.state.lookup(key, now)
	if !prev.repeated {
		return turn
	}
	if prev.kind == sessionStreamRejected {
		if prev.bodyHash == sha256.Sum256(original) {
			turn.PauseSeconds = int((prev.until.Sub(now) + time.Second - 1) / time.Second)
		}
		return turn
	}
	// Only inspect the large bodies on a recovery candidate. Both the
	// original source and the channel-mapped request must be self-contained.
	_, guardian := openAIGuardianParentAffinityFromContext(ctx)
	if s.strictOpenAISessionAffinity(apiKey.GroupID, PlatformOpenAI, "") || guardian ||
		!OpenAIWSAgentRecoveryCanRetry(ctx) || OpenAIAgentRecoveryNoReplay(ctx) ||
		codexWSAnchorFromContext(ctx) != nil || ctx.Value(openAIEncryptedReasoningAffinityKey{}) == true ||
		ctx.Value(deepseekReferencesKey{}) != nil || ctx.Value(deepseekFileAccountKey{}) != nil ||
		c.GetHeader(openAICodexTurnStateHeader) != "" || ctx.Value(openAIWSFullHistoryClientSourceKey{}) != true ||
		openAIWSHandshakeHasOpaqueResource(parseRawJSONView(original), 0) ||
		(!bytes.Equal(original, forward) && (!openAIWSFullHistoryPayloadPortable(forward) || openAIWSHandshakeHasOpaqueResource(parseRawJSONView(forward), 0))) {
		return turn
	}
	turn.AvoidAccountID = prev.accountID
	return turn
}

func (turn OpenAISessionRecoveryTurn) SelectionContext(ctx context.Context) context.Context {
	if turn.AvoidAccountID == 0 {
		return ctx
	}
	return context.WithValue(ctx, sessionAvoidAccountKey{}, turn.AvoidAccountID)
}

// Observe reports the reason only when the failure threshold was reached.
func (turn OpenAISessionRecoveryTurn) Observe(c *gin.Context, account *Account, original []byte, result *OpenAIForwardResult, err error) string {
	if turn.state == nil || account == nil || account.Platform != PlatformOpenAI || c.Request.Context().Err() != nil || OpenAIHeaderWaitDisconnected(c) ||
		errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) || result != nil && result.ClientDisconnect {
		return ""
	}
	value, _ := c.Get(sessionStreamFailureKey)
	kind, _ := value.(sessionStreamFailure)
	if err == nil && (result == nil || !result.SucceededForScheduling()) {
		return ""
	}
	if code, _, _ := OpenAIUpstreamStreamReadErrorDetails(err); code == OpenAIUpstreamHTTP2StreamErrorCode && value == nil {
		kind = sessionStreamInterrupted
	}
	if err == nil || GetOpsCyberPolicy(c) != nil || IsUpstreamModerationDenied(err) {
		kind = 0
	}
	record := sessionFailureRecord{accountID: account.ID, kind: kind}
	if kind == sessionStreamRejected {
		record.bodyHash = sha256.Sum256(original)
	}
	if !turn.state.observe(turn.key, record, time.Now()) {
		return ""
	}
	if kind == sessionStreamRejected {
		return "repeated_upstream_rejection"
	}
	return "repeated_stream_interruption"
}
