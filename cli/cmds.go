// Package cli implements the prowlarr-mcp command line interface: the cobra commands, flag and config handling, and the MCP server exposing
// Prowlarr's indexers and applications to AI clients.
package cli

import (
	"errors"
	"fmt"
	"strings"

	"github.com/katbyte/go-kt/text"

	"github.com/katbyte/go-kt/version"
	"github.com/katbyte/pandorest/client"
	"github.com/katbyte/prowlarr-mcp/tools"
	"github.com/spf13/cobra"
)

// connection fills the settings, then refuses to start a command that talks to the server without an address and a key, before anything is asked.
func (f *FlagData) connection(cmd *cobra.Command) error {
	if err := f.load(cmd); err != nil {
		return err
	}

	if f.Server == "" {
		return errors.New("server parameter can't be empty")
	}
	if f.Token == "" {
		return errors.New("token parameter can't be empty")
	}

	return nil
}

// toolsetOrder is how `prowlarr-mcp tools` lists the sets: the base first, then the job most sessions are for.
var toolsetOrder = []string{"core", "curation", "setup", "grab", "admin"}

func Make() *cobra.Command {
	root := &cobra.Command{
		Use:   "prowlarr-mcp [command]",
		Short: "prowlarr-mcp is an MCP server and CLI for auditing and running a Prowlarr indexer manager",
		Long: `An MCP server (and CLI) for Prowlarr: audit the indexers and the applications they
feed for what goes wrong - failing, slow and unused indexers, indexers no application
receives, missing seed goals, retired addresses - and fix it, search the indexers, and
manage applications, proxies and tags from an AI client such as Claude Code.
Complete documentation is available at https://github.com/katbyte/prowlarr-mcp`,
		RunE: func(cmd *cobra.Command, _ []string) error {
			_, _ = fmt.Fprintln(cmd.OutOrStdout(), "Run \"prowlarr-mcp help\" for more information about available prowlarr-mcp commands.")
			return nil
		},
	}

	f := configureFlags(root)

	root.AddCommand(&cobra.Command{
		Use:           "version",
		Short:         "Print the version number of prowlarr-mcp",
		Long:          `Print the version number of prowlarr-mcp`,
		Args:          cobra.NoArgs,
		SilenceErrors: true,
		Run: func(cmd *cobra.Command, _ []string) {
			_, _ = fmt.Fprintln(cmd.OutOrStdout(), "prowlarr-mcp "+version.Version)
		},
	})

	root.AddCommand(&cobra.Command{
		Use:   "tools",
		Short: "List the tools and toolsets, and what the current flags would register",
		Long: `Lists every tool prowlarr-mcp would register with the current flags, grouped by toolset,
with its kind (read, write or delete) and what it does.

Needs no server: it reports what would be registered, not what a server accepts.

  prowlarr-mcp tools                                      # the default set (core)
  prowlarr-mcp tools --toolsets all                       # every tool that reads
  prowlarr-mcp tools --toolsets all --enable-write        # and every one that writes, but the deletes
  prowlarr-mcp tools --toolsets curation --enable-write   # audits and the tools that fix what they find
  prowlarr-mcp tools --toolsets all --enable-write --ask  # each write asked about first
  prowlarr-mcp tools -q                                   # names only`,
		Args:          cobra.NoArgs,
		PreRunE:       func(cmd *cobra.Command, _ []string) error { return f.load(cmd) },
		SilenceErrors: true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			cmd.SilenceUsage = true
			out := cmd.OutOrStdout()
			quiet, _ := cmd.Flags().GetBool("quiet")

			opts, err := f.ToolOptions()
			if err != nil {
				return err
			}
			list, err := tools.Describe(opts)
			if err != nil {
				return err
			}

			if quiet {
				for _, t := range list {
					_, _ = fmt.Fprintln(out, t.Name)
				}
				return nil
			}

			byset := map[string][]tools.ToolInfo{}
			for _, t := range list {
				byset[t.Toolset] = append(byset[t.Toolset], t)
			}
			counts := map[string]int{}
			asks := 0
			for _, t := range list {
				counts[t.Kind]++
				if t.Asks {
					asks++
				}
			}

			// a tool that asks the person first says so beside its kind
			width := 6
			if asks > 0 {
				width = 12
			}
			for _, set := range toolsetOrder {
				in := byset[set]
				if len(in) == 0 {
					continue
				}
				_, _ = fmt.Fprintf(out, "\n%s (%d)\n", set, len(in))
				for _, t := range in {
					kind := t.Kind
					if t.Asks {
						kind += ", asks"
					}
					_, _ = fmt.Fprintf(out, "  %-32s %-*s %s\n", t.Name, width, kind, text.FirstSentence(t.Description))
				}
			}
			_, _ = fmt.Fprintf(out, "\n%d tools: %d read, %d write, %d delete\n",
				len(list), counts["read"], counts["write"], counts["delete"])
			if asks > 0 {
				_, _ = fmt.Fprintf(out, "%d ask the person at the client before each call (--ask)\n", asks)
			}
			switch {
			case !opts.EnableWrite:
				_, _ = fmt.Fprintln(out, "tools that write or delete are hidden; --enable-write registers the writes, and --enable-delete beside it the deletes")
			case !opts.EnableDelete:
				_, _ = fmt.Fprintln(out, "delete tools are hidden; --enable-delete registers them")
			}
			_, _ = fmt.Fprintf(out, "\ntoolsets: all, %s\n", strings.Join(tools.ToolsetNames(), ", "))
			_, _ = fmt.Fprintf(out, "families: %s\n", strings.Join(tools.FamilyNames(), ", "))
			_, _ = fmt.Fprintf(out, "select with --toolsets / PROWLARR_TOOLSETS; core is always included. "+
				"Default is %s - use --toolsets all for every tool.\n", strings.Join(DefaultToolsets, ","))

			return nil
		},
	})
	if c, _, err := root.Find([]string{"tools"}); err == nil {
		c.Flags().BoolP("quiet", "q", false, "print tool names only")
	}

	root.AddCommand(&cobra.Command{
		Use:           "info",
		Short:         "Check connectivity and print Prowlarr's version and indexers",
		Long:          `Connects to the configured Prowlarr and prints its version and platform, and its indexers and applications.`,
		Args:          cobra.NoArgs,
		PreRunE:       func(cmd *cobra.Command, _ []string) error { return f.connection(cmd) },
		SilenceErrors: true,
		RunE: func(cmd *cobra.Command, _ []string) error {
			cmd.SilenceUsage = true
			out := cmd.OutOrStdout()

			pc, err := f.NewClient()
			if err != nil {
				return err
			}

			s, err := client.Record(pc.GetSystemStatus(cmd.Context()))
			if err != nil {
				return err
			}
			idx, err := pc.GetIndexer(cmd.Context())
			if err != nil {
				return err
			}
			apps, err := pc.GetApplications(cmd.Context())
			if err != nil {
				return err
			}

			_, _ = fmt.Fprintf(out, "%s %s on %s %s at %s\n", s.AppName, s.Version, s.OsName, s.OsVersion, pc.Client.BaseURL)
			for _, i := range idx.Answer {
				state := "enabled"
				if i.Enable == nil || !*i.Enable {
					state = "disabled"
				}
				_, _ = fmt.Fprintf(out, "  indexer %q (%s, %s) %s\n", i.Name, i.Protocol, i.Privacy, state)
			}
			for _, a := range apps.Answer {
				_, _ = fmt.Fprintf(out, "  application %q (%s) sync %s\n", a.Name, a.Implementation, a.SyncLevel)
			}
			return nil
		},
	})

	root.AddCommand(serveCmd(f))

	return root
}
