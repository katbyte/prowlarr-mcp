package cli

import (
	"fmt"

	"github.com/katbyte/go-kt/clog"
	"github.com/katbyte/go-kt/httpc"
	"github.com/katbyte/go-kt/mcp/registry"
	"github.com/katbyte/go-kt/mcp/server"
	"github.com/katbyte/go-kt/settings"
	"github.com/katbyte/pandorest/client"
	"github.com/katbyte/prowlarr-mcp/sdk/prowlarr"
	"github.com/katbyte/prowlarr-mcp/tools"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

const (
	toolName = "prowlarr-mcp"
	// envPrefix starts every environment variable the tool reads: PROWLARR_SERVER for --server
	envPrefix = "PROWLARR"
)

// FlagData is every setting the tool takes. The command line fills what was typed, and load the rest from the environment and the settings file.
type FlagData struct {
	Server                 string
	Token                  string
	CertificateFingerprint string

	// Tools is which tools a session gets and Serve is how the server is reached: the settings every server shares, declared by go-kt
	Tools registry.Selection
	Serve server.Options

	// flags holds every setting, and from says where one not typed comes from
	flags *pflag.FlagSet
	from  settings.From
}

func configureFlags(root *cobra.Command) *FlagData {
	pflags := root.PersistentFlags()
	f := &FlagData{Serve: server.Options{Name: toolName, EnvPrefix: envPrefix}, flags: pflags, from: settings.From{Prefix: envPrefix, File: "." + toolName}}

	pflags.StringVarP(&f.Server, "server", "s", "", "Prowlarr's url, e.g. http://nas:9696 (with its URL base, if it has one)")
	pflags.StringVarP(&f.Token, "token", "t", "", "Prowlarr's API key (consider exporting to PROWLARR_TOKEN instead)")
	pflags.StringVar(&f.CertificateFingerprint, "certificate-fingerprint", "", "for a Prowlarr on https with a certificate of its own: trust only the certificate with this SHA-256 fingerprint, whatever name is on it")

	registry.Flags(pflags, &f.Tools, "groups of tools to register: all, core (default), curation, setup, grab, admin, or a resource family like indexer (core is always included)")
	server.Flags(pflags, &f.Serve)
	settings.Flags(pflags, f.from)

	return f
}

// load fills every setting not typed on the command line from the environment, or else from the settings file. A command that reads a setting calls
// it first; one that reads none, as version, still runs beside a settings file that is wrong. A setting that is wrong is said alone, with no list of
// every flag after it.
func (f *FlagData) load(cmd *cobra.Command) error {
	if err := settings.Load(f.flags, f.from); err != nil {
		cmd.SilenceUsage = true

		return err
	}

	return nil
}

// NewClient is a client for the configured server, which says what it sends and is sent to the process's log at the level PROWLARR_LOG sets, with the
// API key hidden. Given a fingerprint, it speaks only to a server showing that certificate.
func (f *FlagData) NewClient() (*prowlarr.Client, error) {
	opts := []client.Option{client.WithLog(clog.Log)}
	if f.CertificateFingerprint != "" {
		pinned, err := httpc.Certificate{Fingerprint: f.CertificateFingerprint}.TLS()
		if err != nil {
			return nil, fmt.Errorf("the certificate fingerprint (--certificate-fingerprint / PROWLARR_CERTIFICATE_FINGERPRINT): %w", err)
		}
		opts = append(opts, client.WithTLS(pinned))
	}

	return prowlarr.New(f.Server, f.Token, opts...)
}

// DefaultToolsets is what the binary registers when neither --toolsets nor --allow-tools is given: enough to find things and read them, and nothing
// that writes. The whole surface is thousands of tokens of tool definitions before a question is asked, which is a poor thing to spend a client's
// context on by default. Ask for more with --toolsets, or --toolsets all for everything.
var DefaultToolsets = []string{"core"}

// ToolOptions maps the flags onto the tool registration options. An allow list with no --toolsets is the whole choice: it already says which tools to
// load, so the default set is not added to it. Beside --toolsets it adds its tools to the sets. A session only reads unless --enable-write says
// otherwise.
func (f *FlagData) ToolOptions() (tools.Options, error) {
	if err := f.Tools.Check(envPrefix); err != nil {
		return tools.Options{}, err
	}
	sel := f.Tools.WithDefaultSets(DefaultToolsets...)

	return tools.Options{
		EnableWrite:  sel.EnableWrite,
		EnableDelete: sel.EnableDelete,
		Ask:          sel.Ask,
		Toolsets:     sel.Toolsets,
		Allow:        sel.Allow,
		Deny:         sel.Deny,
	}, nil
}
