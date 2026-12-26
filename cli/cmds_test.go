package cli

import (
	"bytes"
	"slices"
	"strings"
	"testing"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

const (
	coreTool = "indexer_get"
	cmdTools = "tools"
	// flagDelete is the switch for deletes, which no listing of every flag leaves out
	flagDelete = "--enable-delete"
)

// isolate keeps a developer's own settings out of a run: with a real server configured in ~/.prowlarr-mcp or the environment, info would connect to it.
func isolate(t *testing.T, home string) {
	t.Helper()

	t.Setenv("HOME", home)
	t.Chdir(t.TempDir())

	// a variable set to nothing is one not set
	f := configureFlags(&cobra.Command{Use: toolName})
	f.flags.VisitAll(func(flag *pflag.Flag) { t.Setenv(f.from.EnvName(flag.Name), "") })
}

// run executes the command tree the binary builds, beside an empty home folder, and returns what it printed.
func run(t *testing.T, args ...string) (string, error) {
	t.Helper()

	return runAt(t, t.TempDir(), args...)
}

// runAt is run beside a home folder of the test's own, for one with a settings file in it.
func runAt(t *testing.T, home string, args ...string) (string, error) {
	t.Helper()

	isolate(t, home)

	root := Make()
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&out)
	root.SetArgs(args)
	err := root.Execute()

	return out.String(), err
}

//nolint:paralleltest // the environment and the home folder are the process's, and run sets both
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

//nolint:paralleltest // the environment and the home folder are the process's, and run sets both
func TestVersionCommand(t *testing.T) {
	out, err := run(t, "version")
	if err != nil || !strings.HasPrefix(out, "prowlarr-mcp ") {
		t.Errorf("version = %q, %v", out, err)
	}
}

// A command that talks to the server refuses to start without a server and token, before any connection is attempted.
//
//nolint:paralleltest // the environment and the home folder are the process's, and run sets both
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
//nolint:paralleltest // the environment and the home folder are the process's, and run sets both
func TestToolsCommand(t *testing.T) {
	out, err := run(t, cmdTools)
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
	for _, want := range []string{"toolsets:", "families:", "--toolsets all", "--enable-write", flagDelete} {
		if !strings.Contains(out, want) {
			t.Errorf("%q missing from the footer:\n%s", want, out)
		}
	}
}

//nolint:paralleltest // the environment and the home folder are the process's, and run sets both
func TestToolsCommandToolsets(t *testing.T) {
	out, err := run(t, cmdTools, "--toolsets", "curation", "--enable-write", "-q")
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

	out, err = run(t, cmdTools, "--toolsets", "all", "--enable-write", flagDelete)
	if err != nil {
		t.Fatalf("tools --toolsets all: %v", err)
	}
	if !strings.Contains(out, "indexer_delete") || strings.Contains(out, "delete tools are hidden") {
		t.Errorf("--enable-delete did not list the delete tools:\n%s", out)
	}
}

// Every tool only reads until --enable-write says otherwise, and the deletes need it beside them.
//
//nolint:paralleltest // the environment and the home folder are the process's, and run sets both
func TestToolsCommandOnlyReadsUnlessToldToWrite(t *testing.T) {
	out, err := run(t, cmdTools, "--toolsets", "all")
	if err != nil {
		t.Fatalf("tools --toolsets all: %v", err)
	}
	if strings.Contains(out, "indexer_edit") || strings.Contains(out, "indexer_delete") || !strings.Contains(out, "0 write, 0 delete") || !strings.Contains(out, "tools that write or delete are hidden") {
		t.Errorf("with nothing said, a tool that changes is listed, or the footer does not say how to get them:\n%s", out)
	}

	out, err = run(t, cmdTools, "--toolsets", "all", "--enable-write")
	if err != nil || !strings.Contains(out, "indexer_edit") || strings.Contains(out, "indexer_delete") || !strings.Contains(out, "delete tools are hidden") {
		t.Errorf("--enable-write did not list the writes and leave out the deletes: %v\n%s", err, out)
	}

	if _, err := run(t, cmdTools, flagDelete); err == nil || !strings.Contains(err.Error(), "--enable-delete needs --enable-write") {
		t.Errorf("--enable-delete alone: %v, want it refused", err)
	}
	if _, err := run(t, cmdTools, "--read-only"); err == nil || !strings.Contains(err.Error(), "unknown flag: --read-only") {
		t.Errorf("--read-only, a setting long gone: %v, want it refused", err)
	}
}

// --ask marks each tool that changes as asking first and loads none itself, so without --enable-write it is refused, as nothing is left to ask about.
//
//nolint:paralleltest // the environment and the home folder are the process's, and run sets both
func TestToolsCommandWithAsk(t *testing.T) {
	out, err := run(t, cmdTools, "--toolsets", "all", "--enable-write", "--ask")
	if err != nil {
		t.Fatalf("tools --toolsets all --enable-write --ask: %v", err)
	}
	if !strings.Contains(out, "write, asks") || strings.Contains(out, "read, asks") || strings.Contains(out, "indexer_delete") || !strings.Contains(out, "ask the person at the client before each call (--ask)") {
		t.Errorf("--ask did not mark the tools that change, and those alone:\n%s", out)
	}

	out, err = run(t, cmdTools, "--toolsets", "all", "--enable-write", "--ask", flagDelete)
	if err != nil || !strings.Contains(out, "delete, asks") {
		t.Errorf("--ask --enable-delete did not mark the deletes: %v\n%s", err, out)
	}

	if _, err := run(t, cmdTools, "--ask"); err == nil || !strings.Contains(err.Error(), "--ask needs --enable-write") {
		t.Errorf("--ask alone: %v, want it refused", err)
	}
}

//nolint:paralleltest // the environment and the home folder are the process's, and run sets both
func TestToolsCommandRejectsAnUnknownToolset(t *testing.T) {
	_, err := run(t, cmdTools, "--toolsets", "nope")
	if err == nil {
		t.Fatal("an unknown toolset should fail the command")
	}
	if !strings.Contains(err.Error(), "curation") {
		t.Errorf("the error should name the valid sets: %v", err)
	}
}

// Every command that reads a setting reads the settings file in the home folder, and stops on one that is wrong, saying so alone. One that reads
// none still runs beside it, and a file in the folder the tool is started in is not read.
//
//nolint:paralleltest // the environment and the home folder are the process's, and run sets both
func TestCommandsReadTheSettingsFile(t *testing.T) {
	home := t.TempDir()
	write(t, home, ".prowlarr-mcp", "TOOLSETS=grab\n")
	out, err := runAt(t, home, cmdTools, "-q")
	if listed := strings.Fields(out); err != nil || !slices.Contains(listed, grabTool) {
		t.Errorf("tools beside a file naming the grab set listed %v, %v", listed, err)
	}

	isolate(t, t.TempDir())
	write(t, ".", ".prowlarr-mcp", "TOOLSETS=grab\n")
	root := Make()
	var here bytes.Buffer
	root.SetOut(&here)
	root.SetArgs([]string{cmdTools, "-q"})
	if err := root.Execute(); err != nil || slices.Contains(strings.Fields(here.String()), grabTool) {
		t.Errorf("a settings file in the folder started in was read: %v\n%s", err, here.String())
	}

	wrong := t.TempDir()
	path := write(t, wrong, ".prowlarr-mcp", "SERVER="+testServer+"\nENABLE_WRITES=true\n")
	for _, args := range [][]string{{cmdTools}, {"info"}, {"serve"}} {
		out, err := runAt(t, wrong, args...)
		if err == nil || !strings.Contains(err.Error(), "ENABLE_WRITES in "+path+" names no setting") {
			t.Errorf("%v beside a file with a name that is no setting = %v, want the start stopped", args, err)
		}
		if strings.Contains(out, flagDelete) {
			t.Errorf("%v beside a wrong settings file listed every flag:\n%s", args, out)
		}
	}
	if out, err := runAt(t, wrong, "version"); err != nil || !strings.HasPrefix(out, toolName+" ") {
		t.Errorf("version beside a wrong settings file = %q, %v", out, err)
	}
}
