package cli

import (
	"bytes"
	"strings"
	"testing"

	"github.com/spf13/viper"
)

// viper is global, so none of these can run in parallel.
const coreTool = "indexer_get"

// run executes the command tree the binary builds and returns what it printed.
func run(t *testing.T, args ...string) (string, error) {
	t.Helper()

	viper.Reset()
	t.Cleanup(viper.Reset)
	// a developer's own ~/.prowlarr-mcp must not leak into the run: with a real server configured, info would connect to it
	t.Setenv("HOME", t.TempDir())
	t.Chdir(t.TempDir())

	root, err := Make()
	if err != nil {
		t.Fatalf("Make: %v", err)
	}
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&out)
	root.SetArgs(args)
	err = root.Execute()

	return out.String(), err
}

//nolint:paralleltest // viper is global state; Make mutates it
func TestMakeBuildsTheCommands(t *testing.T) {
	out, err := run(t, "--help")
	if err != nil {
		t.Fatalf("--help: %v", err)
	}
	for _, want := range []string{"serve", "info", "version", "tools"} {
		if !strings.Contains(out, want) {
			t.Errorf("%q is missing from --help:\n%s", want, out)
		}
	}

	out, err = run(t)
	if err != nil || !strings.Contains(out, "prowlarr-mcp help") {
		t.Errorf("bare invocation = %q, %v", out, err)
	}
}

//nolint:paralleltest // viper is global state; Make mutates it
func TestVersionCommand(t *testing.T) {
	out, err := run(t, "version")
	if err != nil || !strings.HasPrefix(out, "prowlarr-mcp ") {
		t.Errorf("version = %q, %v", out, err)
	}
}

// A command that talks to the server refuses to start without a server and token, before any connection is attempted.
//
//nolint:paralleltest // viper is global state; Make mutates it
func TestInfoNeedsConnectionParams(t *testing.T) {
	_, err := run(t, "info")
	if err == nil || !strings.Contains(err.Error(), "server") {
		t.Errorf("info with nothing configured = %v, want a complaint about server", err)
	}
	_, err = run(t, "serve", "--server", "http://nas:9696")
	if err == nil || !strings.Contains(err.Error(), "token") {
		t.Errorf("serve with no token = %v, want a complaint about token", err)
	}
}

// `prowlarr-mcp tools` needs no server, so it has to work with nothing configured - which is also what makes it the one command a test can drive end
// to end.
//
//nolint:paralleltest // viper is global state; Make mutates it
func TestToolsCommand(t *testing.T) {
	out, err := run(t, "tools")
	if err != nil {
		t.Fatalf("tools: %v", err)
	}

	// the default is core, so those are listed and nothing else is
	for _, want := range []string{"core", "server_info", "indexer_list", coreTool} {
		if !strings.Contains(out, want) {
			t.Errorf("%q missing from `tools`:\n%s", want, out)
		}
	}
	if strings.Contains(out, "audit_duplicates") {
		t.Error("an audit tool is listed by default; the default is core")
	}
	// and it says how to get more
	for _, want := range []string{"toolsets:", "families:", "--toolsets all", "--enable-write", "--enable-delete"} {
		if !strings.Contains(out, want) {
			t.Errorf("%q missing from the footer:\n%s", want, out)
		}
	}
}

//nolint:paralleltest // viper is global state; Make mutates it
func TestToolsCommandToolsets(t *testing.T) {
	out, err := run(t, "tools", "--toolsets", "curation", "--enable-write", "-q")
	if err != nil {
		t.Fatalf("tools --toolsets curation: %v", err)
	}
	lines := strings.Fields(out)
	if len(lines) < 20 {
		t.Errorf("curation listed %d tools, want the whole set", len(lines))
	}
	if !strings.Contains(out, "audit_duplicates") {
		t.Error("audit_duplicates missing from curation")
	}
	if !strings.Contains(out, coreTool) {
		t.Error("core was not included alongside curation")
	}

	// -q prints names only, so nothing should carry a description
	if strings.Contains(out, "read ") || strings.Contains(out, "Find ") {
		t.Errorf("-q printed more than names:\n%s", out)
	}

	out, err = run(t, "tools", "--toolsets", "all", "--enable-write", "--enable-delete")
	if err != nil {
		t.Fatalf("tools --toolsets all: %v", err)
	}
	if !strings.Contains(out, "indexer_delete") || strings.Contains(out, "delete tools are hidden") {
		t.Errorf("--enable-delete did not list the delete tools:\n%s", out)
	}
}

// Every tool only reads until --enable-write says otherwise, the deletes need it beside them, and --read-only says the default out loud, so beside
// --enable-write it is refused.
//
//nolint:paralleltest // viper is global state; Make mutates it
func TestToolsCommandOnlyReadsUnlessToldToWrite(t *testing.T) {
	out, err := run(t, "tools", "--toolsets", "all")
	if err != nil {
		t.Fatalf("tools --toolsets all: %v", err)
	}
	if strings.Contains(out, "indexer_edit") || strings.Contains(out, "indexer_delete") || !strings.Contains(out, "0 write, 0 delete") || !strings.Contains(out, "tools that write or delete are hidden") {
		t.Errorf("with nothing said, a tool that changes is listed, or the footer does not say how to get them:\n%s", out)
	}

	same, err := run(t, "tools", "--toolsets", "all", "--read-only")
	if err != nil || same != out {
		t.Errorf("--read-only listed something other than the default: %v\n%s", err, same)
	}

	out, err = run(t, "tools", "--toolsets", "all", "--enable-write")
	if err != nil || !strings.Contains(out, "indexer_edit") || strings.Contains(out, "indexer_delete") || !strings.Contains(out, "delete tools are hidden") {
		t.Errorf("--enable-write did not list the writes and leave out the deletes: %v\n%s", err, out)
	}

	if _, err := run(t, "tools", "--enable-delete"); err == nil || !strings.Contains(err.Error(), "--enable-delete needs --enable-write") {
		t.Errorf("--enable-delete alone: %v, want it refused", err)
	}
	if _, err := run(t, "tools", "--read-only", "--enable-write"); err == nil || !strings.Contains(err.Error(), "contradict each other") {
		t.Errorf("--read-only beside --enable-write: %v, want it refused", err)
	}
}

// --ask marks each tool that changes as asking first and loads none itself, so without --enable-write or beside --read-only it is refused, as nothing
// is left to ask about.
//
//nolint:paralleltest // viper is global state; Make mutates it
func TestToolsCommandWithAsk(t *testing.T) {
	out, err := run(t, "tools", "--toolsets", "all", "--enable-write", "--ask")
	if err != nil {
		t.Fatalf("tools --toolsets all --enable-write --ask: %v", err)
	}
	if !strings.Contains(out, "write, asks") || strings.Contains(out, "read, asks") || strings.Contains(out, "indexer_delete") || !strings.Contains(out, "ask the person at the client before each call (--ask)") {
		t.Errorf("--ask did not mark the tools that change, and those alone:\n%s", out)
	}

	out, err = run(t, "tools", "--toolsets", "all", "--enable-write", "--ask", "--enable-delete")
	if err != nil || !strings.Contains(out, "delete, asks") {
		t.Errorf("--ask --enable-delete did not mark the deletes: %v\n%s", err, out)
	}

	if _, err := run(t, "tools", "--ask"); err == nil || !strings.Contains(err.Error(), "--ask needs --enable-write") {
		t.Errorf("--ask alone: %v, want it refused", err)
	}
	if _, err := run(t, "tools", "--ask", "--read-only"); err == nil || !strings.Contains(err.Error(), "contradict each other") {
		t.Errorf("--ask beside --read-only: %v, want it refused", err)
	}
}

//nolint:paralleltest // viper is global state; Make mutates it
func TestToolsCommandRejectsAnUnknownToolset(t *testing.T) {
	_, err := run(t, "tools", "--toolsets", "nope")
	if err == nil {
		t.Fatal("an unknown toolset should fail the command")
	}
	if !strings.Contains(err.Error(), "curation") {
		t.Errorf("the error should name the valid sets: %v", err)
	}
}
