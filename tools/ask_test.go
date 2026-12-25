package tools

import (
	"context"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/katbyte/prowlarr-mcp/sdk/prowlarr"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// askingSession is a session of every tool, chosen by opts, to a client that answers each question it is asked with reply. asked is what it has been
// asked so far.
func askingSession(t *testing.T, f *fakeServer, opts Options, reply string) (cs *mcp.ClientSession, asked func() []string) {
	t.Helper()

	client, err := prowlarr.New(f.srv.URL, "k")
	if err != nil {
		t.Fatal(err)
	}
	srv := newTestServer()
	opts.Toolsets = []string{"all"}
	if _, err := RegisterAll(srv, client, opts); err != nil {
		t.Fatal(err)
	}

	st, ct := mcp.NewInMemoryTransports()
	if _, err := srv.Connect(context.Background(), st, nil); err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var questions []string
	answer := func(_ context.Context, req *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
		mu.Lock()
		defer mu.Unlock()
		questions = append(questions, req.Params.Message)

		return &mcp.ElicitResult{Action: reply}, nil
	}
	cs, err = mcp.NewClient(&mcp.Implementation{Name: "c", Version: "0"}, &mcp.ClientOptions{ElicitationHandler: answer}).Connect(context.Background(), ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cs.Close() })

	return cs, func() []string {
		mu.Lock()
		defer mu.Unlock()

		return slices.Clone(questions)
	}
}

// With Ask, each call of a tool that changes runs only once the person at the client says yes to it, and a tool that only reads is not asked about.
func TestAsk(t *testing.T) {
	t.Parallel()

	for _, reply := range []string{"accept", "decline", "cancel"} {
		t.Run(reply, func(t *testing.T) {
			t.Parallel()

			f := newFakeServer(t)
			f.answer("GET /api/v1/tag", []any{map[string]any{"id": 1, "label": "tv"}})
			f.answer("GET /api/v1/tag/detail", []any{map[string]any{"id": 1, "label": "shows"}})
			f.answer("PUT /api/v1/tag/1", map[string]any{"id": 1, "label": "shows"})
			cs, asked := askingSession(t, f, Options{EnableWrite: true, Ask: true}, reply)

			mustCall(t, cs, "tag_list", nil)
			if got := asked(); len(got) != 0 {
				t.Errorf("a tool that only reads asked %q", got)
			}

			res, err := cs.CallTool(t.Context(), &mcp.CallToolParams{Name: "tag_edit", Arguments: map[string]any{"tag": "tv", "label": "shows"}})
			if err != nil {
				t.Fatal(err)
			}
			got := asked()
			if len(got) != 1 || !strings.Contains(got[0], "run tag_edit?") || !strings.Contains(got[0], "label: shows") {
				t.Errorf("the question = %q, want one naming the tool and what it was called with", got)
			}
			sent := len(f.sent("PUT /api/v1/tag/1"))
			if reply == "accept" {
				if res.IsError || sent != 1 {
					t.Errorf("said yes: %v, %d sent, want the tag renamed", res.Content, sent)
				}

				return
			}
			if !res.IsError || sent != 0 {
				t.Errorf("said %s: %v, %d sent, want it refused and nothing sent", reply, res.Content, sent)
			}
		})
	}
}

// A call that only shows what it would do is not asked about: a delete without confirm, and a settings change every setting of which waits for
// confirm. A settings change that would go through without confirm is asked about, and so is each of them once confirm is given.
func TestAskLeavesAPreviewAlone(t *testing.T) {
	t.Parallel()

	f := newFakeServer(t)
	cs, asked := askingSession(t, f, Options{EnableWrite: true, Ask: true, EnableDelete: true}, "decline")

	mustCall(t, cs, "profile_delete", map[string]any{"profile": "Standard"})
	mustCall(t, cs, "server_settings_edit", map[string]any{"section": "host", "settings": map[string]any{"port": 9797, "ApiKey": "ffffffffffffffff"}})
	if got := asked(); len(got) != 0 {
		t.Fatalf("a call that only shows what it would do was asked about: %q", got)
	}

	for i, call := range []struct {
		tool string
		args map[string]any
		want string
	}{
		{"profile_delete", map[string]any{"profile": "Standard", "confirm": true}, "run profile_delete? It deletes."},
		{"server_settings_edit", map[string]any{"section": "host", "settings": map[string]any{"logLevel": "debug"}}, "settings.logLevel: debug"},
		{"server_settings_edit", map[string]any{"section": "host", "settings": map[string]any{"port": 9797, "logLevel": "debug"}}, "settings.port: 9797"},
		{"server_settings_edit", map[string]any{"section": "host", "settings": map[string]any{"apiKey": "ffffffffffffffff"}, "confirm": true}, "settings.apiKey: (hidden)"},
	} {
		callError(t, cs, call.tool, call.args)
		if got := asked(); len(got) != i+1 || !strings.Contains(got[i], call.want) || strings.Contains(got[i], "ffffffffffffffff") || strings.Contains(got[i], "confirm") {
			t.Errorf("%s %v: the questions = %q, want one more saying %q, with no credential and no confirm", call.tool, call.args, got, call.want)
		}
	}
	if n := len(f.sent("PUT /api/v1/config/host/1")) + len(f.sent("DELETE /api/v1/appprofile/1")); n != 0 {
		t.Errorf("%d changes were sent though the person said no to each", n)
	}
}

// A client that cannot ask its user is refused a tool that asks, and told why.
func TestAskNeedsAClientThatAsks(t *testing.T) {
	t.Parallel()

	f := newFakeServer(t)
	f.answer("GET /api/v1/tag", []any{map[string]any{"id": 1, "label": "tv"}})
	cs := session(t, f, Options{EnableWrite: true, Ask: true})

	if msg := callError(t, cs, "tag_edit", map[string]any{"tag": "tv", "label": "shows"}); !strings.Contains(msg, "cannot ask its user") {
		t.Errorf("a client that cannot ask was told %q", msg)
	}
	if n := len(f.sent("PUT /api/v1/tag/1")); n != 0 {
		t.Errorf("%d changes were sent for a client that cannot ask", n)
	}
}
