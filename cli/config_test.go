package cli

import (
	"crypto/sha256"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/katbyte/go-kt/httpc"
	"github.com/katbyte/pandorest/client"
	"github.com/spf13/cobra"
)

const (
	testServer = "http://nas:9696"
	testTool   = "indexer_get"
	// grabTool is a tool the grab set alone holds
	grabTool    = "downloadclient_list"
	denyDeletes = "*_delete"
	// on is how a boolean is switched on from the environment or a file
	on = "true"
)

// load reads a command line as the binary does and fills the rest of the settings from the environment given and the settings file in home.
// Reading the settings is go-kt's and tested there; what is tested here is that every setting of this tool is read that way.
func load(t *testing.T, home string, env map[string]string, args ...string) (*FlagData, error) {
	t.Helper()

	root := &cobra.Command{Use: toolName}
	f := configureFlags(root)
	f.from.Home = home
	f.from.Getenv = func(name string) (string, bool) {
		value, set := env[name]

		return value, set
	}
	if err := root.ParseFlags(args); err != nil {
		t.Fatalf("ParseFlags: %v", err)
	}
	err := f.load(root)

	return f, err
}

func write(t *testing.T, dir, name, body string) string {
	t.Helper()

	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}

	return path
}

// A flag beats the environment, and the environment the settings file, so a container can override what is baked into an image.
func TestSettingsComeFromFlagsTheEnvironmentAndTheHomeFile(t *testing.T) {
	t.Parallel()

	home := t.TempDir()
	write(t, home, ".prowlarr-mcp", "SERVER=http://from-home\nTOKEN=from-home\nCERTIFICATE_FINGERPRINT=AB:CD\nENABLE_WRITE=true\nPROWLARR_ENABLE_DELETE=true\nDENY_TOOLS="+denyDeletes+"\nLISTEN=:1\n")

	f, err := load(t, home, map[string]string{"PROWLARR_SERVER": "http://from-env", "PROWLARR_CERTIFICATE_FINGERPRINT": "EF:01"}, "--certificate-fingerprint", "23:45")
	if err != nil {
		t.Fatal(err)
	}
	if f.CertificateFingerprint != "23:45" || f.Server != "http://from-env" || f.Token != "from-home" {
		t.Errorf("fingerprint %q, server %q, token from the file %t: want the flag, the environment, and the file for the rest", f.CertificateFingerprint, f.Server, f.Token == "from-home")
	}
	if !f.Tools.EnableWrite || !f.Tools.EnableDelete || !slices.Equal(f.Tools.Deny, []string{denyDeletes}) || f.Serve.Listen != ":1" || f.Serve.Name != toolName || f.Serve.EnvPrefix != envPrefix {
		t.Errorf("the settings every server shares: %+v, %+v", f.Tools, f.Serve)
	}

	// with nothing anywhere, nothing is set: the tool only reads, over stdio
	if f, err := load(t, t.TempDir(), nil); err != nil || f.Server != "" || f.Token != "" || f.Tools.EnableWrite || f.Serve.Listen != "" {
		t.Errorf("with nothing given = %+v, %v", f, err)
	}
}

// Every documented PROWLARR_* variable has to reach its setting: one that does not is invisible until someone sets it and nothing happens.
func TestEveryEnvironmentVariableReachesItsSetting(t *testing.T) {
	t.Parallel()

	for _, env := range []struct {
		key, value string
		check      func(*FlagData) bool
	}{
		{"PROWLARR_SERVER", testServer, func(f *FlagData) bool { return f.Server == testServer }},
		{"PROWLARR_TOKEN", "tok", func(f *FlagData) bool { return f.Token == "tok" }},
		{"PROWLARR_CERTIFICATE_FINGERPRINT", "AB:CD", func(f *FlagData) bool { return f.CertificateFingerprint == "AB:CD" }},
		{"PROWLARR_ENABLE_WRITE", on, func(f *FlagData) bool { return f.Tools.EnableWrite }},
		{"PROWLARR_ENABLE_DELETE", on, func(f *FlagData) bool { return f.Tools.EnableDelete }},
		{"PROWLARR_ASK", on, func(f *FlagData) bool { return f.Tools.Ask }},
		{"PROWLARR_LISTEN", ":8080", func(f *FlagData) bool { return f.Serve.Listen == ":8080" }},
		{"PROWLARR_AUTH_TOKEN", "bearer", func(f *FlagData) bool { return f.Serve.AuthToken == "bearer" }},
		{"PROWLARR_ALLOW_NO_AUTH", on, func(f *FlagData) bool { return f.Serve.AllowNoAuth }},
		{"PROWLARR_TOOLSETS", "curation", func(f *FlagData) bool { return slices.Equal(f.Tools.Toolsets, []string{"curation"}) }},
		{"PROWLARR_ALLOW_TOOLS", testTool, func(f *FlagData) bool { return slices.Equal(f.Tools.Allow, []string{testTool}) }},
		{"PROWLARR_DENY_TOOLS", denyDeletes, func(f *FlagData) bool { return slices.Equal(f.Tools.Deny, []string{denyDeletes}) }},
	} {
		if f, err := load(t, t.TempDir(), map[string]string{env.key: env.value}); err != nil || !env.check(f) {
			t.Errorf("%s=%s did not reach its setting: %v", env.key, env.value, err)
		}
	}
}

// --config names a settings file to read in place of the one in home, which is how a second instance serves a second Prowlarr: it must not come up
// with another's settings, so a named file that is not there stops the start. So does a name in either file that is no setting. --read-only was a
// setting once: a file that still holds it is told so, and not quietly left to do nothing.
func TestTheSettingsFile(t *testing.T) {
	t.Parallel()

	home, elsewhere := t.TempDir(), t.TempDir()
	write(t, home, ".prowlarr-mcp", "SERVER=http://from-home\nTOKEN=from-home\n")
	named := write(t, elsewhere, "second", "SERVER=http://from-named\n")

	for name, how := range map[string]struct {
		env  map[string]string
		args []string
	}{
		"the flag":     {nil, []string{"--config", named}},
		"the variable": {map[string]string{"PROWLARR_CONFIG": named}, nil},
	} {
		if f, err := load(t, home, how.env, how.args...); err != nil || f.Server != "http://from-named" || f.Token != "" {
			t.Errorf("a file named by %s: server %q, token set %t, %v; want the named file alone", name, f.Server, f.Token != "", err)
		}
	}
	if _, err := load(t, home, nil, "--config", filepath.Join(elsewhere, "no-such-file")); err == nil || !strings.Contains(err.Error(), "no-such-file") {
		t.Errorf("a named file that is not there: %v, want the start stopped", err)
	}

	const key = "a-key-no-error-may-hold"
	for name, body := range map[string]string{"READ_ONLY": "SERVER=" + testServer + "\nREAD_ONLY=true\n", "ENABLE_WRITES": "ENABLE_WRITES=true\nTOKEN=" + key + "\n"} {
		wrong := t.TempDir()
		path := write(t, wrong, ".prowlarr-mcp", body)
		if _, err := load(t, wrong, nil); err == nil || !strings.Contains(err.Error(), name+" in "+path+" names no setting") || strings.Contains(err.Error(), key) {
			t.Errorf("a file holding %s: %v, want the start stopped naming it and the file", name, err)
		}
	}

	// a line that cannot be read is said to be wrong without being repeated: it may be the one holding the API key
	bad := t.TempDir()
	path := write(t, bad, ".prowlarr-mcp", "SERVER="+testServer+"\n"+key+"\n")
	if _, err := load(t, bad, nil); err == nil || !strings.Contains(err.Error(), "line 2 of "+path) || !strings.Contains(err.Error(), "each line is NAME=value") || strings.Contains(err.Error(), key) {
		t.Errorf("a line that cannot be read: %v", err)
	}
}

// NewClient is where a missing server or token, or a server URL that is not one, is caught, before anything tries to talk to Prowlarr.
func TestNewClientValidation(t *testing.T) {
	t.Parallel()

	if _, err := (&FlagData{}).NewClient(); err == nil {
		t.Error("a client with no server should be refused")
	}
	if _, err := (&FlagData{Server: testServer}).NewClient(); err == nil {
		t.Error("a client with no token should be refused")
	}
	if _, err := (&FlagData{Server: "nas:9696", Token: "t"}).NewClient(); err == nil {
		t.Error("a server URL with no scheme should be refused")
	}
	if _, err := (&FlagData{Server: testServer, Token: "t"}).NewClient(); err != nil {
		t.Errorf("a complete configuration was refused: %v", err)
	}
}

// A Prowlarr on https with a certificate of its own is reached when that certificate's fingerprint is given, and refused when another is, or none, or
// one that does not read.
func TestNewClientTrustsACertificateByItsFingerprint(t *testing.T) {
	t.Parallel()

	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"appName":"Prowlarr","version":"2.6.5"}`))
	}))
	// the handshakes refused below are the point, not news
	srv.Config.ErrorLog = log.New(io.Discard, "", 0)
	srv.StartTLS()
	t.Cleanup(srv.Close)
	own, other := sha256.Sum256(srv.Certificate().Raw), sha256.Sum256([]byte("another certificate"))

	for _, c := range []struct {
		name, fingerprint string
		reached           bool
	}{
		{"its own", httpc.Fingerprint(own[:]), true},
		{"another", httpc.Fingerprint(other[:]), false},
		{"no", "", false},
	} {
		pc, err := (&FlagData{Server: srv.URL, Token: "t", CertificateFingerprint: c.fingerprint}).NewClient()
		if err != nil {
			t.Fatalf("%s fingerprint: %v", c.name, err)
		}

		st, err := client.Record(pc.GetSystemStatus(t.Context()))
		if reached := err == nil && st.Version == "2.6.5"; reached != c.reached {
			t.Errorf("with %s fingerprint, reached = %v (%v)", c.name, reached, err)
		}
	}

	if _, err := (&FlagData{Server: srv.URL, Token: "t", CertificateFingerprint: "not one"}).NewClient(); err == nil {
		t.Error("a fingerprint that does not read was taken")
	}
}
