package main

import (
	"fmt"
	"os"

	"github.com/multica-ai/multica/server/internal/legacycli"
)

var (
	version = "dev"
	commit  = "unknown"
	date    = "unknown"
)

func main() {
	legacycli.SetVersion(version, commit, date)
	if legacycli.RunPreparationHelperIfRequested() {
		return
	}
	legacycli.CleanupStaleUpdateArtifacts()
	if err := legacycli.RootCommand().Execute(); err != nil {
		if err != legacycli.ErrSilent() {
			fmt.Fprintln(os.Stderr, legacycli.FormatError(err))
		}
		os.Exit(legacycli.ExitCode(err))
	}
}
