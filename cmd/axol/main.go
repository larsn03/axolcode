// axol — AxolCode terminal agent. Entry point.
package main

import (
	"context"
	"fmt"
	"os"

	"github.com/spf13/cobra"

	"github.com/larsn03/axolcode/internal/config"
	"github.com/larsn03/axolcode/internal/mcp"
	"github.com/larsn03/axolcode/internal/session"
	"github.com/larsn03/axolcode/internal/tui"
)

var (
	version = "0.1.0"
	commit  = "dev"
)

func main() {
	root := &cobra.Command{
		Use:   "axol [project-dir]",
		Short: "AxolCode — an agentic terminal assistant that grows things back",
		Long: "AxolCode is a terminal agent for coding, research and general work.\n" +
			"Starts an interactive session; all work happens in the TUI.\n" +
			"Positional argument picks the project directory: 'axol .' or 'axol ~/src/thing'.",
		Args:          cobra.MaximumNArgs(1),
		SilenceUsage:  true,
		SilenceErrors: true,
		Version:       version + " (" + commit + ")",
		RunE:          run,
	}
	f := root.Flags()
	f.String("ssh", "", "work on a remote project: alias from ssh: or user@host")
	f.String("dir", ".", "local project directory to work in")
	f.String("model", "", "override model reference (provider/model-id)")
	f.String("mode", "", "permission mode: manual | accept_edits | plan | yolo")

	root.AddCommand(&cobra.Command{
		Use:   "doctor",
		Short: "Check config, providers and SearXNG reachability",
		RunE:  doctor,
	})

	// explicit: the positional project-dir arg would otherwise swallow
	// cobra's built-in version command
	root.AddCommand(&cobra.Command{
		Use:                "version",
		Short:              "Print the version",
		DisableFlagParsing: true,
		Run: func(c *cobra.Command, _ []string) {
			fmt.Fprintf(c.OutOrStdout(), "axol version %s (%s)\n", version, commit)
		},
	})

	if err := root.Execute(); err != nil {
		fmt.Fprintln(os.Stderr, "axol:", err)
		os.Exit(1)
	}
}

func run(cmd *cobra.Command, args []string) error {
	f := cmd.Flags()

	// positional dir wins over --dir; with --ssh it names the remote project
	flagDir, _ := f.GetString("dir")
	argDir := ""
	if len(args) == 1 {
		argDir = args[0]
	}

	_, created, err := config.EnsureHome()
	if err != nil {
		return err
	}
	if created {
		home, _ := config.Home()
		fmt.Fprintln(os.Stderr, "first run: wrote starter config to", home+"/config.yaml")
	}

	cfg, err := config.Load()
	if err != nil {
		return err
	}
	if v, _ := f.GetString("model"); v != "" {
		cfg.Model = v
	}
	if v, _ := f.GetString("mode"); v != "" {
		cfg.Permissions.Mode = v
	}

	// housekeeping: drop old transcripts per retention policy
	_, _ = session.Prune(tui.SessionsDir(), cfg.Sessions.RetentionDays)

	ctx := context.Background()
	// lazy (default): no dialing at startup — doctor probes, the agent
	// connects per need via mcp_connect. auto-connect dials everything now.
	mcpMgr := mcp.NewManager(cfg)
	if !cfg.MCP.LazyLoad {
		mcpMgr = mcp.ConnectAll(ctx, cfg)
	}

	sshTarget, _ := f.GetString("ssh")
	var sessionStartErr error
	var app *tui.App
	if sshTarget != "" {
		project := "" // remote home unless named explicitly
		if argDir != "" {
			project = argDir
		} else if f.Changed("dir") {
			project = flagDir
		}
		remote, err := tui.NewSSHSession(cfg, sshTarget, project)
		if err != nil {
			sessionStartErr = fmt.Errorf("ssh session: %w", err)
		} else {
			app = tui.New(cfg, remote, mcpMgr)
		}
	} else {
		dir := flagDir
		if argDir != "" {
			dir = argDir
		}
		if fi, err := os.Stat(dir); err != nil {
			return fmt.Errorf("project directory %q: %w", dir, err)
		} else if !fi.IsDir() {
			return fmt.Errorf("project directory %q is not a directory", dir)
		}
		abs, _ := absPath(dir)
		local, err := tui.NewSession(cfg, abs)
		if err != nil {
			sessionStartErr = err
		} else {
			app = tui.New(cfg, local, mcpMgr)
		}
	}
	if sessionStartErr != nil {
		return sessionStartErr
	}

	tui.Version = version
	return app.Run()
}

func absPath(p string) (string, error) {
	wd, err := os.Getwd()
	if err != nil {
		return p, err
	}
	if p == "" || p == "." {
		return wd, nil
	}
	if p[0] == '/' {
		return p, nil
	}
	return wd + "/" + p, nil
}
