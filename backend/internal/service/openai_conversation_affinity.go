package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/openai"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

// A successful conversation binding is advisory. It is separate from both
// provider ownership and the eager per-session binding used during admission.
type OpenAIConversationAffinity struct {
	groupID   int64
	binding   string
	accountID int64
	promptKey string
}

type conversationPreferenceKey struct{}
type conversationPromptKey struct{}

var conversationPromptKeyRejectedMessage = regexp.MustCompile(`(?i)(?:unknown|unsupported)[ _-]+parameter\s*(?::|=|is)?\s*["']?prompt_cache_key(?:["']|\b)`)

func (s *OpenAIGatewayService) PrepareConversationAffinity(c *gin.Context, apiKey *APIKey, original []byte, model string) OpenAIConversationAffinity {
	if c == nil || c.Request == nil || apiKey == nil || apiKey.ID <= 0 || apiKey.GroupID == nil || *apiKey.GroupID <= 0 ||
		!openai.IsCodexOfficialClientByHeaders(c.GetHeader("User-Agent"), c.GetHeader("originator")) ||
		!shouldAutoInjectPromptCacheKeyForCompat(model) || c.GetHeader(openCodeSessionAffinityHeader) != "" ||
		c.GetHeader(openAICodexTurnStateHeader) != "" || s.strictOpenAISessionAffinity(apiKey.GroupID, PlatformOpenAI, "") {
		return OpenAIConversationAffinity{}
	}
	ctx := c.Request.Context()
	_, guardian := openAIGuardianParentAffinityFromContext(ctx)
	if guardian || isControlledExperiment(ctx) || !OpenAIWSAgentRecoveryCanRetry(ctx) || OpenAIAgentRecoveryNoReplay(ctx) ||
		codexWSAnchorFromContext(ctx) != nil || ctx.Value(openAIEncryptedReasoningAffinityKey{}) == true ||
		ctx.Value(deepseekReferencesKey{}) != nil || ctx.Value(deepseekFileAccountKey{}) != nil ||
		ctx.Value(conversationSourceValidKey{}) != true {
		return OpenAIConversationAffinity{}
	}
	root := parseRawJSONView(original)
	identity := resolveOpenAIClientSessionIdentity(c, original)
	if identity.metadata.Status != OpenAIClientSessionIdentityResolved ||
		openAI409HasProviderState(original) || root.Get("conversation_id").String() != "" ||
		!openAIWSReplayToolsPortable(root.Get("tools")) ||
		openAIWSHandshakeHasOpaqueResource(root, 0) || openAIWSFullHistoryHasOwnedResource(root, 0) {
		return OpenAIConversationAffinity{}
	}
	// Fixed-size digests include the identity kind and requested model. Prompt
	// contents, rotating transport IDs, effort and selected account are absent.
	keyID, groupID := apiKey.ID, *apiKey.GroupID
	identityDigest := sha256.Sum256([]byte(identity.identity.kind + "\x00" + identity.identity.value))
	modelDigest := sha256.Sum256([]byte(model))
	sum := sha256.Sum256([]byte(fmt.Sprintf("codex:v1:%d:%d:%x:%x", keyID, groupID, identityDigest, modelDigest)))
	id := hex.EncodeToString(sum[:20])
	a := OpenAIConversationAffinity{groupID: groupID}
	if !root.Get("prompt_cache_key").Exists() && !root.Get("prompt_cache_options").Exists() && !root.Get("prompt_cache_retention").Exists() {
		a.promptKey = "conv_" + id
	}
	if s.cache != nil {
		binding := "conversation:v1:" + id
		lookup, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
		defer cancel()
		accountID, err := s.cache.GetSessionAccountID(lookup, groupID, s.openAISessionCacheKey(binding))
		if err == nil || errors.Is(err, ErrStickySessionNotFound) {
			a.binding, a.accountID = binding, accountID
		}
	}
	return a
}

func (a OpenAIConversationAffinity) SelectionContext(ctx context.Context) context.Context {
	if a.accountID <= 0 || openAISameAccountRetryFromContext(ctx).accountID != 0 {
		return ctx
	}
	return context.WithValue(ctx, conversationPreferenceKey{}, a)
}

func conversationPreferredAccount(ctx context.Context, groupID *int64, current int64) int64 {
	a, ok := ctx.Value(conversationPreferenceKey{}).(OpenAIConversationAffinity)
	if ok && a.groupID == derefGroupID(groupID) && a.accountID > 0 {
		return a.accountID
	}
	return current
}

// A successful-conversation preference must not make cleanup for its account
// appear to invalidate the ordinary session's different sticky owner.
func conversationPreferenceDiffers(ctx context.Context, groupID *int64, session string) bool {
	snapshot := openAIStickyBindingSnapshotFromContext(ctx, groupID, session)
	return snapshot != nil && conversationPreferredAccount(ctx, groupID, snapshot.accountID) != snapshot.accountID
}

func (a OpenAIConversationAffinity) ForwardContext(ctx context.Context) context.Context {
	if a.promptKey == "" {
		return ctx
	}
	return context.WithValue(ctx, conversationPromptKey{}, a.promptKey)
}

func (s *OpenAIGatewayService) RememberConversationAccount(c *gin.Context, a OpenAIConversationAffinity, account *Account, result *OpenAIForwardResult) {
	if a.binding == "" || account == nil || !account.IsOpenAI() || result == nil || !result.SucceededForScheduling() ||
		result.ClientDisconnect || result.OpenAIWSMode || OpenAIHeaderWaitDisconnected(c) || c.Request.Context().Err() != nil ||
		GetOpsCyberPolicy(c) != nil || GetActualOpenAIUpstreamEndpoint(c) != openAIResponsesUpstreamEndpoint {
		return
	}
	// The original legacy session belongs to another namespace. Do not use
	// it as fallback or dual-write it when publishing this success.
	ctx, cancel := context.WithTimeout(c.Request.Context(), 100*time.Millisecond)
	defer cancel()
	ctx = context.WithValue(ctx, openAILegacySessionHashKey, "")
	ctx = withOpenAIStickyBindingSnapshot(ctx, &a.groupID, a.binding, a.accountID, true)
	_ = s.BindStickySession(ctx, &a.groupID, a.binding, account.ID)
}

func addConversationPromptKey(ctx context.Context, account *Account, model string, body []byte) ([]byte, string) {
	key, _ := ctx.Value(conversationPromptKey{}).(string)
	if key == "" || !account.IsOpenAIApiKey() || account.UsesOpenAICodexProtocol() || account.IsOpenAIPassthroughEnabled() ||
		account.HasManagedOpenAIConnections() || account.AuthConnectionID != "" || account.IsSIWCEnabled() ||
		!shouldAutoInjectPromptCacheKeyForCompat(model) || gjson.GetBytes(body, "prompt_cache_key").Exists() {
		return body, ""
	}
	patched, err := sjson.SetBytes(body, "prompt_cache_key", key)
	if err != nil {
		return body, ""
	}
	return patched, key
}

// Only a complete, explicit unsupported-field response can undo our own
// addition. Client keys are never eligible, even if they look generated.
func rejectedConversationPromptKey(status int, response []byte) bool {
	if status != http.StatusBadRequest || !openAIEncryptedJSONUnambiguous(response) {
		return false
	}
	code := strings.ToLower(extractUpstreamErrorCode(response))
	message := strings.ToLower(extractUpstreamErrorMessage(response))
	param := gjson.GetBytes(response, "error.param").String()
	named := conversationPromptKeyRejectedMessage.MatchString(message)
	otherNamed := openAIResponsesRejectedParamFromMessage(message)
	if !isExplicitOpenAIResponsesFieldRejection(code, message) {
		return false
	}
	if param == "prompt_cache_key" {
		return otherNamed == "" && (named || strings.Contains(message, "unsupported parameter") || strings.Contains(message, "unknown parameter"))
	}
	return param == "" && named && otherNamed == ""
}
