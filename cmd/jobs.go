package cmd

import (
	"fmt"

	"bootimus/internal/admin"
	"bootimus/internal/diskimage"
	"bootimus/internal/jobs"
	"bootimus/internal/mirror"

	"github.com/spf13/cobra"
)

var jobsCmd = &cobra.Command{
	Use:   "jobs",
	Short: "List downloads, extractions, mirror syncs, unattended installs and disk image jobs",
	Long: `List the queued, running and recent jobs of the server.

Progress is a few seconds behind the admin interface. Cancel and retry jobs
there, or through the API.`,
	Args: cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		cmd.SilenceUsage = true
		cmd.SilenceErrors = true
		store := openStore()
		defer store.Close()
		manager := jobs.New(store)
		manager.AddSource("mirror", admin.MirrorJobs{Mirrors: mirror.NewManager(store, resolveMirrorsDir())})
		manager.AddSource("disk", admin.DiskImageJobs{Imaging: diskimage.New(store, diskimage.Config{}, nil)})
		manager.AddSource("install", admin.InstallJobs{Orders: installOrders(store)})
		list, err := manager.List()
		if err != nil {
			return err
		}
		if asJSON, _ := cmd.Flags().GetBool("json"); asJSON {
			return printJSON(cmd.OutOrStdout(), list)
		}
		if len(list) == 0 {
			fmt.Fprintln(cmd.OutOrStdout(), "There are no jobs.")
			return nil
		}
		table := newTable(cmd.OutOrStdout(), "ID", "KIND", "NAME", "STATE", "PROGRESS", "FINISHED", "ERROR")
		for _, job := range list {
			table.row(job.ID, job.Kind, job.Title, job.State, jobProgress(job), when(job.FinishedAt), orDash(job.Error, "-"))
		}
		return table.Flush()
	},
}

func jobProgress(job jobs.Job) string {
	switch {
	case job.BytesTotal > 0:
		return fmt.Sprintf("%.0f%% of %s", job.Percent, mirror.FormatBytes(job.BytesTotal))
	case job.BytesDone > 0:
		return mirror.FormatBytes(job.BytesDone)
	}
	return "-"
}

func init() {
	jobsCmd.Flags().Bool("json", false, "Print as JSON")
	rootCmd.AddCommand(jobsCmd)
}
