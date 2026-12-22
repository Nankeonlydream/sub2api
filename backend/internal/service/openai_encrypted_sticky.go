package service

import (
	"bytes"
	"context"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/pkg/openai"
	"github.com/tidwall/gjson"
)

type openAIEncryptedReasoningAffinityKey struct{}

// WithOpenAIEncryptedReasoningAffinity marks Responses requests with opaque
// encrypted input before account selection. It does not change hard admission
// or capacity decisions.
func WithOpenAIEncryptedReasoningAffinity(ctx context.Context, body []byte) context.Context {
	// Escaped keys may still contain the field, so retain the original lookup.
	if !bytes.Contains(body, []byte("encrypted")) && !bytes.Contains(body, []byte(`\u`)) {
		return context.WithValue(ctx, openAIEncryptedReasoningAffinityKey{}, false)
	}
	input := gjson.GetBytes(body, "input")
	found := false
	visit := func(item gjson.Result) {
		kind := strings.TrimSpace(item.Get("type").String())
		if kind == "compaction" || kind == "compaction_summary" || kind == "agent_message" {
			return
		}
		found = openAIInputItemHasOpaqueEncryptedContent(item, 0)
	}
	if input.IsArray() {
		input.ForEach(func(_, item gjson.Result) bool { visit(item); return !found })
	} else if input.IsObject() {
		visit(input)
	}
	return context.WithValue(ctx, openAIEncryptedReasoningAffinityKey{}, found)
}

func openAIInputItemHasOpaqueEncryptedContent(value gjson.Result, depth int) bool {
	if depth > 32 {
		return false
	}
	if value.IsObject() {
		if encrypted := value.Get("encrypted_content"); encrypted.Type == gjson.String && encrypted.String() != "" {
			return true
		}
		if args := value.Get("encrypted_function_args"); args.IsArray() && len(args.Array()) > 0 {
			return true
		}
	}
	found := false
	value.ForEach(func(_, child gjson.Result) bool {
		found = openAIInputItemHasOpaqueEncryptedContent(child, depth+1)
		return !found
	})
	return found
}

// Prefer the account that produced opaque Astra history. Normal sticky
// admission, availability checks and a full slot can still force failover.
func (req OpenAIAccountScheduleRequest) preferGPT63ReplayAccount() bool {
	return req.Platform == PlatformOpenAI && req.EncryptedReasoning && req.StickyAccountID > 0 &&
		strings.TrimSpace(req.SessionHash) != "" && strings.TrimSpace(req.PreviousResponseID) == "" &&
		req.GuardianParentAccountID == 0 && req.RequiredImageCapability == "" && openai.GPT63ModelID(req.RequestedModel) != ""
}
