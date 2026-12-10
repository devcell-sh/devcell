package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"

	"runtime"

	"github.com/devcell-sh/devcell/internal/config"
	"github.com/devcell-sh/devcell/internal/engine/docker"
	"github.com/devcell-sh/devcell/internal/telemetry"
	"github.com/devcell-sh/devcell/internal/ux"
	"github.com/spf13/cobra"
)

var (
	psGlobal bool
	psAll    bool
)

var psCmd = &cobra.Command{
	Use:   "ps",
	Short: "Show running cells in the current workspace",
	Long: `Show running DevCell containers, filtered to the current workspace by default.
Use --all to show all cells across all workspaces, including stopped containers.
Use --global to show running cells across all workspaces.`,
	RunE: runPS,
}

func init() {
	psCmd.Flags().BoolVar(&psGlobal, "global", false, "show running cells from all workspaces")
	psCmd.Flags().BoolVar(&psAll, "all", false, "show all cells across all workspaces, including stopped")
	rootCmd.AddCommand(psCmd)
}

func runPS(cmd *cobra.Command, _ []string) error {
	applyOutputFlags()
	telemetry.Track("ps", map[string]any{"global": psGlobal, "all": psAll})

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	showStopped := psAll
	cells, err := docker.ListCells(ctx, showStopped)
	if err != nil {
		return err
	}

	if !psGlobal && !psAll {
		ws := config.ResolveWorkspaceName(os.Getenv)
		cells = docker.FilterByWorkspace(cells, ws, true)
	}

	homes := hostHomes()
	if psAll {
		headers := []string{"CELL", "ENGINE", "STATUS", "PROJECT", "UPTIME"}
		rows := make([][]string, 0, len(cells))
		for _, c := range cells {
			uptime := c.Uptime
			if c.Status != "running" {
				uptime = "—"
			}
			rows = append(rows, []string{
				friendlyCellName(c.Name),
				"docker",
				c.Status,
				docker.ShortenPath(c.Project, homes...),
				uptime,
			})
		}
		ux.PrintTable(headers, rows)
	} else {
		headers := []string{"CELL", "STATUS", "UPTIME", "PROJECT"}
		rows := make([][]string, 0, len(cells))
		for _, c := range cells {
			rows = append(rows, []string{
				c.Name,
				c.Status,
				c.Uptime,
				docker.ShortenPath(c.Project, homes...),
			})
		}
		ux.PrintTable(headers, rows)
	}
	return nil
}

// hostHomes returns candidate home directory prefixes for path shortening.
// Inside a container, $HOME is /home/<user>, but Docker labels store the
// host path (e.g. /Users/<user> on macOS). Include both so paths shorten
// regardless of where the command runs.
func hostHomes() []string {
	home := os.Getenv("HOME")
	user := os.Getenv("HOST_USER")
	if user == "" {
		user = os.Getenv("USER")
	}
	homes := []string{home}
	if runtime.GOOS == "linux" && user != "" {
		macHome := "/Users/" + user
		if macHome != home {
			homes = append(homes, macHome)
		}
	}
	return homes
}
