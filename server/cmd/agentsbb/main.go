// Command agentsbb is the Go entrypoint for the AgentsBB CLI refactor.
//
// The RongCloud client SDK has no Go port, so the official JS SDK runs in a
// small sidecar process (packages/agentsbb-cli/src/rongcloud-bridge.ts) and
// this binary talks to it over stdin/stdout JSON RPC. Workspace commands from
// the legacy Go CLI will be merged into this root command in later phases.
package main

import (
	"context"
	"fmt"
	"os"
	"time"

	"github.com/spf13/cobra"

	"github.com/multica-ai/multica/server/internal/devicecli/rongcloudbridge"
)

var version = "dev"

func main() {
	root := &cobra.Command{
		Use:           "agentsbb",
		Short:         "AgentsBB CLI — multi-agent roundtable device runtime",
		SilenceUsage:  true,
		SilenceErrors: true,
	}
	root.Version = version
	root.SetVersionTemplate("agentsbb {{.Version}}\n")

	var bridgePath string
	root.PersistentFlags().StringVar(&bridgePath, "bridge-path", "", "path to the RongCloud bridge executable (or set AGENTSBB_RONGCLOUD_BRIDGE)")

	doctor := &cobra.Command{
		Use:   "doctor",
		Short: "Check the CLI and bundled RongCloud SDK bridge",
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			bridge, err := rongcloudbridge.Start(ctx, rongcloudbridge.Options{
				BinaryPath: bridgePath,
				Stderr:     os.Stderr,
			})
			if err != nil {
				return err
			}
			defer func() { _ = bridge.Close() }()
			if err := bridge.WaitReady(ctx); err != nil {
				return fmt.Errorf("rongcloud bridge did not become ready: %w", err)
			}
			if err := bridge.Ping(ctx); err != nil {
				return fmt.Errorf("rongcloud bridge ping failed: %w", err)
			}
			fmt.Fprintln(cmd.OutOrStdout(), "rongcloud bridge: ok")
			return nil
		},
	}
	root.AddCommand(doctor)

	if err := root.Execute(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
