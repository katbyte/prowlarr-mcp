package cli

import (
	"github.com/katbyte/go-kt/clog"
	"github.com/katbyte/go-kt/mcp/server"
	"github.com/katbyte/go-kt/version"
	"github.com/katbyte/prowlarr-mcp/tools"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/spf13/cobra"
)

func serveCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "serve",
		Short: "Run the MCP server (stdio by default, HTTP with --listen)",
		Long: `Runs the MCP server for AI clients such as Claude Code.

Without --listen it speaks MCP over stdio: register it in .mcp.json with the PROWLARR_*
environment variables set. With --listen (PROWLARR_LISTEN, e.g. :8080) it serves the
Streamable HTTP transport at /mcp instead, for an always-on deployment such as the
docker-compose.yml in this repo. --auth-token (PROWLARR_AUTH_TOKEN) is then required, and
clients must send "Authorization: Bearer <token>"; to serve with no token at all, which
lets anyone who can reach the port use every tool, say so with --allow-no-auth
(PROWLARR_ALLOW_NO_AUTH=true).

Every tool only reads unless --enable-write (PROWLARR_ENABLE_WRITE=true) is given; the
tools that delete need --enable-delete as well.

With --ask (PROWLARR_ASK=true), each call of a tool that changes or deletes asks the person
at the client first. It loads no tool the other flags leave out, so it needs --enable-write.`,
		Args:          cobra.NoArgs,
		PreRunE:       ValidateParams(connectionParams),
		SilenceErrors: true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			cmd.SilenceUsage = true

			f := GetFlags()
			if err := f.check(); err != nil {
				return err
			}
			client, err := f.NewClient()
			if err != nil {
				return err
			}

			// the tool list never changes, since a tool's schemas are built on its first call, and tools taking or answering the same type share it
			srv := mcp.NewServer(&mcp.Implementation{
				Name:    "prowlarr",
				Title:   "Prowlarr Indexer Auditor",
				Version: version.Version,
			}, &mcp.ServerOptions{Instructions: server.Instructions(tools.Instructions...), Capabilities: server.FixedTools(), SchemaCache: mcp.NewSchemaCache()})

			registered, err := tools.RegisterAll(srv, client, f.ToolOptions())
			if err != nil {
				return err
			}
			clog.Log.Infof("registered %d tools", len(registered))

			return server.Run(cmd.Context(), srv, f.serveOptions())
		},
	}
}

// serveOptions is how this tool serves: stdio, or HTTP at --listen behind --auth-token, with the health probe a container asks outside the check. The
// serving itself is go-kt's.
func (f *FlagData) serveOptions() server.Options {
	return server.Options{
		Listen:      f.Listen,
		AuthToken:   f.AuthToken,
		AllowNoAuth: f.AllowNoAuth,
		Name:        "prowlarr-mcp",
		EnvPrefix:   "PROWLARR",
	}
}
