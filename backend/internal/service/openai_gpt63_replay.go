package service

import (
	"bytes"
	"strings"

	"github.com/google/uuid"
	"github.com/tidwall/gjson"
)

// Some relays emit an unphased single space before the real message or tool
// call. Codex echoes it on every stateless turn. Never change live output,
// pending turns, provider-owned history or items carrying additional data.
func cleanGPT63Replay(body []byte) ([]byte, bool) {
	if !bytes.Contains(body, []byte("msg_ft_")) {
		return body, false
	}
	root := parseRawJSONView(body)
	if root.Get("store").Type != gjson.False || root.Get("previous_response_id").Exists() || root.Get("conversation").Exists() || hasDuplicateJSONObjectKeys(root) {
		return body, false
	}
	input := root.Get("input")
	if !input.IsArray() {
		return body, false
	}
	items := input.Array()
	keep := make([]string, 0, len(items))
	for i, item := range items {
		switch item.Get("type").Str {
		case "item_reference", "agent_message", "compaction", "compaction_summary":
			return body, false
		}
		if isGPT63ReplaySpace(item) && hasGPT63ReplaySuccessor(items[i+1:]) {
			continue
		}
		keep = append(keep, item.Raw)
	}
	if len(keep) == len(items) {
		return body, false
	}
	return replaceOpenAIRawInput(body, input, keep), true
}

// Desktop can place one encrypted reasoning item between a placeholder and
// the visible response. Inspect it without changing its contents or position.
func hasGPT63ReplaySuccessor(rest []gjson.Result) bool {
	if len(rest) > 0 && rest[0].Get("type").Str == "reasoning" {
		r := rest[0]
		if hasDuplicateJSONObjectKeys(r) || !completedOrUnmarked(r) ||
			strings.TrimSpace(r.Get("encrypted_content").Str) == "" || !r.Get("summary").IsArray() {
			return false
		}
		rest = rest[1:]
	}
	if len(rest) == 0 || !completedOrUnmarked(rest[0]) || hasDuplicateJSONObjectKeys(rest[0]) {
		return false
	}
	next := rest[0]
	switch next.Get("type").Str {
	case "function_call", "custom_tool_call":
		return strings.TrimSpace(next.Get("call_id").Str) != ""
	case "message":
		return next.Get("role").Str == "assistant" && strings.TrimSpace(next.Get("content.0.text").Str) != ""
	}
	return false
}

func completedOrUnmarked(item gjson.Result) bool {
	status := item.Get("status")
	return !status.Exists() || status.Str == "completed"
}

func isGPT63ReplaySpace(item gjson.Result) bool {
	if !strings.HasPrefix(item.Get("id").Str, "msg_ft_") || item.Get("type").Str != "message" || item.Get("role").Str != "assistant" ||
		item.Get("status").Str != "completed" {
		return false
	}
	fields := 5
	if meta := item.Get("internal_chat_message_metadata_passthrough"); meta.Exists() {
		// Only the observed placeholder envelope is disposable. Keep any
		// provider extensions, annotations or other content classifications.
		turn := meta.Get("turn_id").Str
		kinds := meta.Get("content_item_kinds")
		if !meta.IsObject() || hasDuplicateOrExcessJSONObjectKeys(meta, 2) ||
			len(turn) != 36 || uuid.Validate(turn) != nil ||
			!kinds.IsArray() || kinds.Get("#").Int() != 1 || kinds.Get("0").Str != "unknown" {
			return false
		}
		fields++
	}
	if hasDuplicateOrExcessJSONObjectKeys(item, fields) {
		return false
	}
	content := item.Get("content")
	if !content.IsArray() || content.Get("#").Int() != 1 {
		return false
	}
	part := content.Get("0")
	if part.Get("type").Str != "output_text" || part.Get("text").Str != " " || hasDuplicateOrExcessJSONObjectKeys(part, 4) {
		return false
	}
	for _, field := range []string{"annotations", "logprobs"} {
		list := part.Get(field)
		if !list.IsArray() || list.Get("#").Int() != 0 {
			return false
		}
	}
	return true
}
