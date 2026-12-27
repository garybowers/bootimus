package cmd

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"bootimus/internal/mirror"
	"bootimus/internal/models"

	"github.com/spf13/cobra"
)

var mirrorLocationCmd = &cobra.Command{
	Use:   "location",
	Short: "Manage where mirrors are stored",
	Long: `Mirrors are stored in the data folder unless you say otherwise. Add a storage
location for each other disk or folder you want to use, then choose it with
"bootimus mirror add --location" or "bootimus mirror move".`,
}

var mirrorLocationListCmd = &cobra.Command{
	Use:   "list",
	Short: "List the storage locations and their free space",
	Args:  cobra.NoArgs,
	RunE: withMirrors(func(m *mirror.Manager, cmd *cobra.Command, args []string) error {
		locations, err := m.Locations()
		if err != nil {
			return err
		}
		out := cmd.OutOrStdout()
		table := newTable(out, "LOCATION", "FOLDER", "FREE", "SIZE", "MIRRORS")
		var problems []string
		for _, l := range locations {
			free, total := mirror.FormatBytes(l.FreeBytes), mirror.FormatBytes(l.TotalBytes)
			if !l.Available {
				free, total = "not available", "-"
				problems = append(problems, l.Error)
			}
			table.row(l.Name, l.Path, free, total, orDash(strings.Join(l.Mirrors, ", "), "-"))
		}
		if err := table.Flush(); err != nil {
			return err
		}
		for _, problem := range problems {
			fmt.Fprintf(out, "Problem: %s\n", problem)
		}
		return nil
	}),
}

var mirrorLocationAddCmd = &cobra.Command{
	Use:   "add <name> <folder>",
	Short: "Add a disk or folder to store mirrors in",
	Long: `Add a storage location. The folder is created if the one above it exists.
Bootimus leaves a small marker file in it, so that it can tell when the disk is
not mounted instead of filling the disk underneath.`,
	Example: `  bootimus mirror location add big-disk /mnt/big/mirrors
  bootimus mirror add debian --preset debian-13 --location big-disk`,
	Args: cobra.ExactArgs(2),
	RunE: withMirrors(func(m *mirror.Manager, cmd *cobra.Command, args []string) error {
		return placeLocation(cmd, args, "Added", m.AddLocation)
	}),
}

var mirrorLocationSetCmd = &cobra.Command{
	Use:   "set <name> <folder>",
	Short: "Tell Bootimus that a storage location's files are now in another folder",
	Long: `Change the folder of a storage location, for example because the disk is mounted
somewhere else. This does not move any files; use "bootimus mirror move" for that.`,
	Args: cobra.ExactArgs(2),
	RunE: withMirrors(func(m *mirror.Manager, cmd *cobra.Command, args []string) error {
		return placeLocation(cmd, args, "Updated", m.SetLocationPath)
	}),
}

func placeLocation(cmd *cobra.Command, args []string, done string, place func(name, path string, takeOver bool) (*models.PackageLocation, error)) error {
	path, err := filepath.Abs(args[1])
	if err != nil {
		return fmt.Errorf("find folder: %w", err)
	}
	takeOver, _ := cmd.Flags().GetBool("take-over")
	location, err := place(args[0], path, takeOver)
	if err != nil {
		return err
	}
	fmt.Fprintf(cmd.OutOrStdout(), "%s storage location %s in %s.\n", done, location.Name, location.Path)
	return nil
}

var mirrorLocationRemoveCmd = &cobra.Command{
	Use:   "remove <name>",
	Short: "Remove a storage location that no mirror uses",
	Args:  cobra.ExactArgs(1),
	RunE: withMirrors(func(m *mirror.Manager, cmd *cobra.Command, args []string) error {
		if err := m.RemoveLocation(args[0]); err != nil {
			return err
		}
		fmt.Fprintf(cmd.OutOrStdout(), "Removed storage location %s.\n", args[0])
		return nil
	}),
}

var mirrorMoveCmd = &cobra.Command{
	Use:   "move <name> <location>",
	Short: "Move a mirror to another storage location",
	Long: `Move a mirror's files to another storage location. Every package is checked as
it is copied, machines can keep installing from the mirror during the move, and
the old copy is only deleted once the new one is complete.`,
	Example: `  bootimus mirror move debian big-disk
  bootimus mirror move debian default`,
	Args: cobra.ExactArgs(2),
	RunE: withMirrors(func(m *mirror.Manager, cmd *cobra.Command, args []string) error {
		ctx, stop := interruptible()
		defer stop()
		out := cmd.OutOrStdout()
		reporter := newSyncReporter(out)
		err := m.Move(ctx, args[0], args[1], reporter.report)
		reporter.finish()
		if errors.Is(err, context.Canceled) {
			return errors.New("the move was stopped; the mirror is still where it was")
		}
		if err != nil {
			return err
		}
		item, err := m.Get(args[0])
		if err != nil {
			return err
		}
		fmt.Fprintln(out, item.Sync.Message)
		return nil
	}),
}

func diskText(m *mirror.Manager, item *models.PackageMirror) string {
	if m.StorageError(item) != "" {
		return "not available"
	}
	return mirror.FormatBytes(m.Usage(item.Name))
}
