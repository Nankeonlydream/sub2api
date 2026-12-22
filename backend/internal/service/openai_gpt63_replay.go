package service

import (
	"bytes"
	"strings"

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
		if i+1 < len(items) && isGPT63ReplaySpace(item) {
			next := items[i+1]
			switch next.Get("type").Str {
			case "function_call", "custom_tool_call":
				if next.Get("call_id").Str != "" {
					continue
				}
			case "message":
				if next.Get("role").Str == "assistant" && strings.TrimSpace(next.Get("content.0.text").Str) != "" {
					continue
				}
			}
		}
		keep = append(keep, item.Raw)
	}
	if len(keep) == len(items) {
		return body, false
	}
	return replaceOpenAIRawInput(body, input, keep), true
}

func isGPT63ReplaySpace(item gjson.Result) bool {
	if !strings.HasPrefix(item.Get("id").Str, "msg_ft_") || item.Get("type").Str != "message" || item.Get("role").Str != "assistant" ||
		item.Get("status").Str != "completed" || hasDuplicateOrExcessJSONObjectKeys(item, 5) {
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
