//go:build acceptance

package tools_test

// The binary itself. The rest of this suite drives one built prowlarr-mcp over stdio with every tool loaded: these start more of it, as a client
// does, over stdio and over HTTP, and check what only the process can get wrong. Its flags and environment reaching the server, a stray line on
// stdout breaking the stdio stream, the bearer check on the endpoint, shutting down cleanly, and refusing to start with a message that says why.

import (
	"bytes"
	"context"
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/katbyte/go-kt/mcp/acctest"
	"github.com/katbyte/prowlarr-mcp/lib/testenv"
	"github.com/katbyte/prowlarr-mcp/tools"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// built is the prowlarr-mcp the suite runs, built once as it starts.
var built binary

// buildBinary builds prowlarr-mcp from this checkout into dir. Under a coverage run it is built with coverage on and writes its counters beside the
// suite's own, so make cover counts what the process ran.
func buildBinary(ctx context.Context, dir string) (binary, error) {
	bin, coverDir := filepath.Join(dir, "prowlarr-mcp"), ""
	args := []string{"build", "-o", bin}
	if f := flag.Lookup("test.gocoverdir"); f != nil && f.Value.String() != "" {
		coverDir = f.Value.String()
		// the main package too: without it the binary registers no exit hook and writes no counters at all
		args = append(args, "-cover", "-coverpkg=.,./tools/...,./sdk/...,./lib/...,./cli/...,./internal/...")
	}
	cmd := exec.CommandContext(ctx, "go", append(args, ".")...) //nolint:gosec // go build of this checkout
	// from the module root
	cmd.Dir = "../.."
	if out, err := cmd.CombinedOutput(); err != nil {
		return binary{}, fmt.Errorf("building prowlarr-mcp: %w\n%s", err, out)
	}

	return binary{path: bin, coverDir: coverDir}, nil
}

// lockedBuffer collects a process's stderr, which it writes while the test reads it.
type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()

	return b.buf.String()
}

// binary is the built prowlarr-mcp and how to run it against the test server.
type binary struct {
	path, coverDir string
}

// command runs the binary in a directory and $HOME of the test's own; see commandIn.
func (b binary) command(t *testing.T, env []string, args ...string) (*exec.Cmd, *lockedBuffer) {
	t.Helper()

	return b.commandIn(context.WithoutCancel(t.Context()), t.TempDir(), env, args...)
}

// commandIn runs the binary in dir, which is its $HOME too, so a .prowlarr-mcp config on the machine running the tests is not read, with the
// connection from the suite's environment and no other PROWLARR_ setting unless given.
func (b binary) commandIn(ctx context.Context, dir string, env []string, args ...string) (*exec.Cmd, *lockedBuffer) {
	cmd := exec.CommandContext(ctx, b.path, args...) //nolint:gosec // the binary this suite built
	cmd.Dir = dir
	for _, kv := range os.Environ() {
		if name, _, _ := strings.Cut(kv, "="); !strings.HasPrefix(name, "PROWLARR_") || slices.Contains([]string{"PROWLARR_SERVER", "PROWLARR_TOKEN"}, name) {
			cmd.Env = append(cmd.Env, kv)
		}
	}
	cmd.Env = append(cmd.Env, "HOME="+dir)
	if b.coverDir != "" {
		cmd.Env = append(cmd.Env, "GOCOVERDIR="+b.coverDir)
	}
	cmd.Env = append(cmd.Env, env...)
	stderr := &lockedBuffer{}
	cmd.Stderr = stderr

	return cmd, stderr
}

// toolsFor is what the server should list for a set of options.
func toolsFor(t *testing.T, opts tools.Options) []string {
	t.Helper()

	infos, err := tools.Describe(opts)
	if err != nil {
		t.Fatal(err)
	}
	names := make([]string, 0, len(infos))
	for _, info := range infos {
		names = append(names, info.Name)
	}

	return names
}

// listed is the tools a session's server lists, sorted.
func listed(t *testing.T, cs *mcp.ClientSession) []string {
	t.Helper()

	res, err := cs.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	names := make([]string, 0, len(res.Tools))
	for _, tool := range res.Tools {
		names = append(names, tool.Name)
	}
	slices.Sort(names)

	return names
}

// callOn calls a tool on a session and returns its structured result.
func callOn(t *testing.T, cs *mcp.ClientSession, name string, args map[string]any) map[string]any {
	t.Helper()

	res, err := cs.CallTool(t.Context(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	if res.IsError {
		t.Fatalf("%s: %v", name, res.Content)
	}
	out, ok := acctest.Answer(res.StructuredContent)
	if !ok {
		t.Fatalf("%s: structured content is %T", name, res.StructuredContent)
	}

	return out
}

func connect(t *testing.T, transport mcp.Transport, stderr *lockedBuffer) *mcp.ClientSession {
	t.Helper()

	cs, err := mcp.NewClient(&mcp.Implementation{Name: "acceptance", Version: "0"}, nil).Connect(t.Context(), transport, nil)
	if err != nil {
		t.Fatalf("connecting to prowlarr-mcp: %v\n%s", err, stderr)
	}

	return cs
}

func TestTheBinary(t *testing.T) {
	if !suite.Ready {
		t.Skip(testenv.NotConfigured)
	}
	bin := built

	t.Run("version and info", func(t *testing.T) {
		cmd, stderr := bin.command(t, nil, "version")
		if out, err := cmd.Output(); err != nil || !strings.HasPrefix(string(out), "prowlarr-mcp ") {
			t.Errorf("version = %q, %v\n%s", out, err, stderr)
		}
		cmd, stderr = bin.command(t, nil, "info")
		if out, err := cmd.Output(); err != nil || !strings.Contains(string(out), `indexer "`+idxUsenet+`" (usenet`) || !strings.Contains(string(out), `application "`+appSonarr+`"`) {
			t.Errorf("info = %q, %v\n%s", out, err, stderr)
		}
	})

	t.Run("stdio", func(t *testing.T) {
		for _, c := range []struct {
			name string
			env  []string
			args []string
			want tools.Options
		}{
			{"the default", nil, nil, tools.Options{Toolsets: []string{"core"}}},
			{"toolsets from the environment", []string{"PROWLARR_TOOLSETS=all", "PROWLARR_ENABLE_WRITE=true", "PROWLARR_ENABLE_DELETE=true"}, nil, tools.Options{Toolsets: []string{"all"}, EnableWrite: true, EnableDelete: true}},
			{"writes from a flag", nil, []string{"--toolsets", "all", "--enable-write"}, tools.Options{Toolsets: []string{"all"}, EnableWrite: true}},
			{"read only from a flag", nil, []string{"--toolsets", "all", "--read-only"}, tools.Options{Toolsets: []string{"all"}}},
		} {
			t.Run(c.name, func(t *testing.T) {
				cmd, stderr := bin.command(t, c.env, append([]string{"serve"}, c.args...)...)
				cs := connect(t, &mcp.CommandTransport{Command: cmd}, stderr)
				if got, want := listed(t, cs), toolsFor(t, c.want); !slices.Equal(got, want) {
					t.Errorf("tools = %v\nwant %v", got, want)
				}
				// a real answer came back over stdout, uncorrupted
				if out := callOn(t, cs, "server_info", nil); !strings.HasPrefix(acctest.Str(out["version"]), "2.") || acctest.Num(t, out["indexers"], "indexers") == 0 {
					t.Errorf("server_info = %v", out)
				}
				// closing stdin ends the process cleanly
				if err := cs.Close(); err != nil {
					t.Errorf("shutting down: %v\n%s", err, stderr)
				}
			})
		}

		t.Run("a write", func(t *testing.T) {
			cmd, stderr := bin.command(t, []string{"PROWLARR_TOOLSETS=all", "PROWLARR_ENABLE_WRITE=true"}, "serve")
			cs := connect(t, &mcp.CommandTransport{Command: cmd}, stderr)
			t.Cleanup(func() { _ = cs.Close() })
			const label = "through-the-binary"
			t.Cleanup(func() { _, _ = suite.Invoke("tag_delete", map[string]any{"label": label}) })
			callOn(t, cs, "indexer_edit", map[string]any{"indexer": idxAnime, "add_tags": []string{label}})
			if !slices.Contains(acctest.Strs(t, indexerRow(t, idxAnime)["tags"], "tags"), label) {
				t.Error("indexer_edit through the binary did not tag the indexer")
			}
			callOn(t, cs, "indexer_edit", map[string]any{"indexer": idxAnime, "remove_tags": []string{label}})
			if slices.Contains(acctest.Strs(t, indexerRow(t, idxAnime)["tags"], "tags"), label) {
				t.Error("indexer_edit through the binary did not untag the indexer")
			}
		})
	})

	t.Run("http", func(t *testing.T) {
		var lc net.ListenConfig
		ln, err := lc.Listen(t.Context(), "tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		addr := ln.Addr().String()
		_ = ln.Close()
		token := fmt.Sprintf("acceptance-%d", time.Now().UnixNano())

		cmd, stderr := bin.command(t, []string{"PROWLARR_TOOLSETS=curation", "PROWLARR_AUTH_TOKEN=" + token}, "serve", "--listen", addr)
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		exited := make(chan error, 1)
		go func() { exited <- cmd.Wait() }()
		stopped := false
		t.Cleanup(func() {
			if !stopped {
				_ = cmd.Process.Kill()
			}
		})

		base := "http://" + addr
		if !acctest.EventuallyWithin(patience, func() bool {
			resp, err := http.Get(base + "/healthz") //nolint:noctx // a probe with the test's own timeout
			if err != nil {
				return false
			}
			_ = resp.Body.Close()
			return resp.StatusCode == http.StatusOK
		}) {
			t.Fatalf("the server never answered /healthz\n%s", stderr)
		}

		req, reqErr := http.NewRequestWithContext(t.Context(), http.MethodPost, base+"/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"initialize"}`))
		if reqErr != nil {
			t.Fatal(reqErr)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
		resp, reqErr := http.DefaultClient.Do(req)
		if reqErr != nil {
			t.Fatal(reqErr)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized {
			t.Errorf("/mcp without the token = HTTP %d, want 401", resp.StatusCode)
		}

		cs := connect(t, &mcp.StreamableClientTransport{
			Endpoint:   base + "/mcp",
			HTTPClient: &http.Client{Transport: bearer{token: token}},
		}, stderr)
		if got, want := listed(t, cs), toolsFor(t, tools.Options{Toolsets: []string{"curation"}}); !slices.Equal(got, want) {
			t.Errorf("tools = %v\nwant %v", got, want)
		}
		if got, want := findings(t, callOn(t, cs, "audit_duplicates", nil)), []string{idxTorrent + "/duplicate"}; !slices.Equal(got, want) {
			t.Errorf("audit_duplicates over HTTP = %v, want %v", got, want)
		}
		_ = cs.Close()

		// SIGTERM drains and exits cleanly
		if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
			t.Fatal(err)
		}
		select {
		case err := <-exited:
			stopped = true
			if err != nil {
				t.Errorf("after SIGTERM the server exited with %v\n%s", err, stderr)
			}
		case <-time.After(15 * time.Second):
			t.Errorf("the server did not exit within 15s of SIGTERM\n%s", stderr)
		}
	})

	t.Run("refuses to start", func(t *testing.T) {
		for _, c := range []struct {
			name string
			env  []string
			args []string
			want string
		}{
			{"without Prowlarr's API key", []string{"PROWLARR_TOKEN="}, []string{"serve"}, "token parameter can't be empty"},
			{"on a port without a bearer token", nil, []string{"serve", "--listen", "127.0.0.1:0"}, "--listen needs --auth-token"},
			{"with deletes and no writes", nil, []string{"serve", "--enable-delete"}, "--enable-delete needs --enable-write"},
			{"told to only read and to write", nil, []string{"serve", "--read-only", "--enable-write"}, "contradict each other"},
		} {
			t.Run(c.name, func(t *testing.T) {
				cmd, stderr := bin.command(t, c.env, c.args...)
				cmd.Stdin = strings.NewReader("")
				ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
				defer cancel()
				if err := cmd.Start(); err != nil {
					t.Fatal(err)
				}
				done := make(chan error, 1)
				go func() { done <- cmd.Wait() }()
				select {
				case err := <-done:
					if err == nil || !strings.Contains(stderr.String(), c.want) {
						t.Errorf("exit %v, stderr %q: want a failure saying %q", err, stderr, c.want)
					}
				case <-ctx.Done():
					_ = cmd.Process.Kill()
					t.Errorf("still running after 30s: want it to refuse to start, saying %q", c.want)
				}
			})
		}
	})
}

// bearer sends the endpoint's token on every request.
type bearer struct{ token string }

func (b bearer) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+b.token)

	return http.DefaultTransport.RoundTrip(r)
}
