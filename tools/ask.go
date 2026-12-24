package tools

import (
	"context"
	"encoding/json"
	"slices"
	"strings"

	mcpregistry "github.com/katbyte/go-kt/mcp/registry"
)

// sayBeforeAsk is a tool's say over one call before the person is asked about it: the call as the registry reads it, given back as it should be.
type sayBeforeAsk = func(context.Context, mcpregistry.AskedCall) (mcpregistry.AskedCall, error)

// beforeAsk gives a tool, already added, its own say over one call before the person is asked about it (--ask).
func (r *registry) beforeAsk(tool string, say sayBeforeAsk) {
	r.queued()
	r.asked[tool] = say
}

// settingsAsked has a settings change without confirm asked about unless every setting it names waits for confirm: only then does it change
// nothing.
func settingsAsked(_ context.Context, call mcpregistry.AskedCall) (mcpregistry.AskedCall, error) {
	var sent struct {
		Settings map[string]json.RawMessage `json:"settings"`
	}
	guarded := json.Unmarshal(call.Arguments, &sent) == nil
	for name := range sent.Settings {
		guarded = guarded && slices.ContainsFunc(reachSettings, func(reach string) bool { return strings.EqualFold(reach, strings.TrimSpace(name)) })
	}
	call.Preview = call.Preview && guarded

	return call, nil
}
