package service

import (
	"strings"

	"github.com/tidwall/gjson"
)

// Never log arbitrary upstream values. An echo describes a protocol field,
// not a measure of compute, and must not affect routing or billing.
func gpt63LogEffort(value string) string {
	switch v := strings.ToLower(strings.TrimSpace(value)); v {
	case "":
		return "missing"
	case "disabled":
		return "persistent"
	case "none", "minimal", "low", "medium", "high", "xhigh", "max", "ultra", "persistent":
		return v
	default:
		return "unknown"
	}
}

func gpt63TerminalEffort(data []byte) (string, bool) {
	reasoning := gjson.GetBytes(data, "response.reasoning")
	raw := reasoning.Get("effort")
	effort := gpt63LogEffort(raw.Str)
	if raw.Exists() && raw.Type != gjson.String && raw.Type != gjson.Null {
		effort = "unknown"
	}
	return effort, effort == "persistent" || reasoning.Get("experimental.persistent").IsObject()
}
