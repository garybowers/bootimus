package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"text/tabwriter"
	"time"

	"bootimus/internal/mirror"
	"bootimus/internal/models"
	"bootimus/internal/profiles"
	"bootimus/internal/server"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"
	"golang.org/x/term"
)

var mirrorCmd = &cobra.Command{
	Use:   "mirror",
	Short: "Manage local mirrors of distribution package repositories",
	Long: `Keep local copies of package repositories, hold updates back, and release
them to your machines when you are ready.

Nothing syncs by itself: a mirror only syncs when you ask it to, unless you
give it a schedule with "bootimus mirror set <name> --schedule".`,
}

type mirrorFlags struct {
	preset, file, location, format, layout, keyFile, keyringPackage, clientKey, schedule string
	upstreams, repos, components, archs, keyURLs, trustedKeys                            []string
	archive                                                                              string
	verify, allowExpired, enabled, manual                                                bool
	parallel, bandwidth, keep, minFree                                                   int
}

func (f *mirrorFlags) register(cmd *cobra.Command) {
	flags := cmd.Flags()
	flags.StringVar(&f.format, "format", "", "Repository format: pacman, apt or rpm")
	flags.StringSliceVar(&f.upstreams, "upstream", nil, "Upstream base URL; repeat it to add fallbacks, tried in order")
	flags.StringSliceVar(&f.repos, "repo", nil, "Repositories to mirror: pacman repositories, apt suites, or rpm repository paths such as releases/44/Everything/{arch}/os")
	flags.StringSliceVar(&f.components, "component", nil, "apt components, such as main")
	flags.StringSliceVar(&f.archs, "arch", nil, "Architectures, as the distribution names them, such as amd64 or x86_64")
	flags.StringVar(&f.layout, "layout", "", "pacman only: where a repository sits under the upstream URL (default \""+mirror.DefaultPacmanLayout+"\")")
	flags.BoolVar(&f.verify, "verify", false, "Check the upstream's signatures while syncing")
	flags.StringVar(&f.keyFile, "key-file", "", "File holding the signing keys to trust")
	flags.StringSliceVar(&f.keyURLs, "key-url", nil, "URL to fetch signing keys from; needs --trusted-key")
	flags.StringSliceVar(&f.trustedKeys, "trusted-key", nil, "Full fingerprint of a key to trust")
	flags.StringVar(&f.keyringPackage, "keyring-package", "", "pacman only: package holding the distribution's keyring; the trusted keys are its master keys")
	flags.BoolVar(&f.allowExpired, "allow-expired", false, "Accept an apt index whose expiry date has passed")
	flags.StringVar(&f.clientKey, "client-key", "", "Key path or URL to put in the client configuration")
	flags.StringVar(&f.archive, "archive", "", "Where to find older packages; {name}, {initial} and {arch} stand for the package (\"none\" switches it off)")
	flags.StringVar(&f.schedule, "schedule", "", "Cron schedule for automatic syncs, such as \"0 3 * * *\" (empty means never)")
	flags.IntVar(&f.parallel, "parallel", mirror.DefaultParallel, "Files to download at the same time")
	flags.IntVar(&f.bandwidth, "bandwidth", 0, "Download limit in megabits per second (0 means no limit)")
	flags.IntVar(&f.keep, "keep", mirror.DefaultKeepSnapshots, "Snapshots to keep, besides those a channel uses (0 keeps them all)")
	flags.IntVar(&f.minFree, "min-free", mirror.DefaultMinFreeGB, "Disk space to always leave free, in GB")
	flags.BoolVar(&f.enabled, "enabled", true, "Serve this mirror and run its schedule")
}

func (f *mirrorFlags) apply(cmd *cobra.Command, m *models.PackageMirror) error {
	changed := cmd.Flags().Changed
	text := map[string]struct {
		target *string
		value  string
	}{
		"format": {&m.Format, f.format}, "layout": {&m.Layout, f.layout}, "keyring-package": {&m.KeyringPackage, f.keyringPackage},
		"client-key": {&m.ClientKey, f.clientKey}, "archive": {&m.Archive, f.archive}, "schedule": {&m.Schedule, f.schedule},
	}
	for name, field := range text {
		if changed(name) {
			*field.target = field.value
		}
	}
	lists := map[string]struct {
		target *models.StringSlice
		value  []string
	}{
		"upstream": {&m.Upstreams, f.upstreams}, "repo": {&m.Repositories, f.repos}, "component": {&m.Components, f.components},
		"arch": {&m.Architectures, f.archs}, "key-url": {&m.KeyURLs, f.keyURLs}, "trusted-key": {&m.TrustedKeys, f.trustedKeys},
	}
	for name, field := range lists {
		if changed(name) {
			*field.target = models.StringSlice(field.value)
		}
	}
	numbers := map[string]struct {
		target *int
		value  int
	}{
		"parallel": {&m.Parallel, f.parallel}, "bandwidth": {&m.BandwidthMbps, f.bandwidth}, "keep": {&m.KeepSnapshots, f.keep}, "min-free": {&m.MinFreeGB, f.minFree},
	}
	for name, field := range numbers {
		if changed(name) {
			*field.target = field.value
		}
	}
	switches := map[string]struct {
		target *bool
		value  bool
	}{
		"verify": {&m.VerifySignatures, f.verify}, "allow-expired": {&m.AllowExpired, f.allowExpired}, "enabled": {&m.Enabled, f.enabled},
	}
	for name, field := range switches {
		if changed(name) {
			*field.target = field.value
		}
	}
	if changed("key-file") {
		m.Keyring = ""
		if f.keyFile != "" {
			data, err := os.ReadFile(f.keyFile)
			if err != nil {
				return fmt.Errorf("read signing key: %w", err)
			}
			if m.Keyring, err = mirror.ArmourKeys(data); err != nil {
				return fmt.Errorf("read signing key: %w", err)
			}
		}
	}
	return nil
}

func withMirrors(run func(m *mirror.Manager, cmd *cobra.Command, args []string) error) func(*cobra.Command, []string) error {
	return func(cmd *cobra.Command, args []string) error {
		cmd.SilenceUsage = true
		cmd.SilenceErrors = true
		root := resolveMirrorsDir()
		if err := validateMirrorsDir(dataDir(), resolveISODir(), resolveBootloadersDir(), root); err != nil {
			return err
		}
		store := openStore()
		defer store.Close()
		manager := mirror.NewManager(store, root)
		manager.Reserve(mirror.Folders(dataDir(), resolveISODir(), resolveBootloadersDir())...)
		manager.SetPresets(profiles.NewManager(store).PackageMirrorPresets)
		return run(manager, cmd, args)
	}
}

func mirrorPresets() ([]mirror.Preset, error) {
	store := openStore()
	defer store.Close()
	return profiles.NewManager(store).PackageMirrorPresets()
}

var mirrorPresetsCmd = &cobra.Command{
	Use:   "presets",
	Short: "List the ready-made mirror settings from the distro profiles",
	Args:  cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		presets, err := mirrorPresets()
		if err != nil {
			return err
		}
		table := newTable(cmd.OutOrStdout(), "PRESET", "NAME", "FORMAT", "SIZE")
		for _, p := range presets {
			table.row(p.ID, p.Name, p.Format, p.SizeHint)
		}
		return table.Flush()
	},
}

func newMirrorAddCmd() *cobra.Command {
	flags := &mirrorFlags{}
	cmd := &cobra.Command{
		Use:   "add <name>",
		Short: "Add a mirror from a preset, a preset file, or your own settings",
		Long: `Add a mirror. The name becomes part of its address: /mirror/<name>/<channel>/.
Adding a mirror does not download anything; run "bootimus mirror plan" to see
how big it is and "bootimus mirror sync" to fetch it.`,
		Example: `  bootimus mirror add arch --preset arch
  bootimus mirror add debian --preset debian-13 --component main
  bootimus mirror add docker --format apt --upstream https://download.docker.com/linux/debian \
      --repo trixie --component stable --arch amd64 --verify --key-file docker.asc
  bootimus mirror add mydistro --file mydistro.json`,
		Args: cobra.ExactArgs(1),
		RunE: withMirrors(func(m *mirror.Manager, cmd *cobra.Command, args []string) error {
			preset, err := choosePreset(flags)
			if err != nil {
				return err
			}
			created := mirror.FromPreset(preset, args[0])
			created.Location = flags.location
			if err := flags.apply(cmd, created); err != nil {
				return err
			}
			if err := m.Create(created, flags.manual); err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			fmt.Fprintf(out, "Added mirror %s. Nothing has been downloaded yet.\n", created.Name)
			for _, warning := range mirror.Warnings(created) {
				fmt.Fprintf(out, "Warning: %s\n", warning)
			}
			if flags.manual {
				fmt.Fprintf(out, "The testing channel gets every update; stable only gets what you promote or approve.\n")
			} else {
				fmt.Fprintf(out, "Every sync releases its updates to all channels. To approve them first, use --manual or \"bootimus mirror channel set\".\n")
			}
			fmt.Fprintf(out, "Next: bootimus mirror plan %s\n", created.Name)
			return nil
		}),
	}
	flags.register(cmd)
	cmd.Flags().StringVar(&flags.preset, "preset", "", "Start from a preset (see \"bootimus mirror presets\")")
	cmd.Flags().StringVar(&flags.file, "file", "", "Start from a preset file written by \"bootimus mirror export\"")
	cmd.Flags().StringVar(&flags.location, "location", mirror.DefaultLocation, "Where to store it (see \"bootimus mirror location list\")")
	cmd.Flags().BoolVar(&flags.manual, "manual", false, "Only release updates to the stable channel after you approve them")
	cmd.MarkFlagsMutuallyExclusive("preset", "file")
	return cmd
}

func choosePreset(flags *mirrorFlags) (models.PackageMirrorPreset, error) {
	if flags.file != "" {
		var preset models.PackageMirrorPreset
		data, err := os.ReadFile(flags.file)
		if err != nil {
			return preset, fmt.Errorf("read preset file: %w", err)
		}
		if err := json.Unmarshal(data, &preset); err != nil {
			return preset, fmt.Errorf("read preset file: %w", err)
		}
		return preset, nil
	}
	if flags.preset == "" {
		return models.PackageMirrorPreset{}, nil
	}
	presets, err := mirrorPresets()
	if err != nil {
		return models.PackageMirrorPreset{}, err
	}
	for _, p := range presets {
		if p.ID == flags.preset {
			return p.PackageMirrorPreset, nil
		}
	}
	return models.PackageMirrorPreset{}, fmt.Errorf("unknown preset %q (run \"bootimus mirror presets\")", flags.preset)
}

func newMirrorSetCmd() *cobra.Command {
	flags := &mirrorFlags{}
	cmd := &cobra.Command{
		Use:   "set <name>",
		Short: "Change a mirror's settings; anything you leave out stays as it is",
		Example: `  bootimus mirror set arch --schedule "0 3 * * 1"
  bootimus mirror set arch --schedule ""
  bootimus mirror set debian --component main,contrib --keep 8`,
		Args: cobra.ExactArgs(1),
		RunE: withMirrors(func(m *mirror.Manager, cmd *cobra.Command, args []string) error {
			if cmd.Flags().NFlag() == 0 {
				return errors.New("nothing to change; give at least one setting (see --help)")
			}
			existing, err := m.Get(args[0])
			if err != nil {
				return err
			}
			if err := flags.apply(cmd, existing); err != nil {
				return err
			}
			if err := m.Update(existing); err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Updated mirror %s.\n", existing.Name)
			for _, warning := range mirror.Warnings(existing) {
				fmt.Fprintf(cmd.OutOrStdout(), "Warning: %s\n", warning)
			}
			return nil
		}),
	}
	flags.register(cmd)
	return cmd
}

var mirrorListCmd = &cobra.Command{
	Use:   "list",
	Short: "List the mirrors",
	Args:  cobra.NoArgs,
	RunE: withMirrors(func(m *mirror.Manager, cmd *cobra.Command, args []string) error {
		mirrors, err := m.List()
		if err != nil {
			return err
		}
		if len(mirrors) == 0 {
			fmt.Fprintln(cmd.OutOrStdout(), "There are no mirrors yet. Add one with \"bootimus mirror add\".")
			return nil
		}
		table := newTable(cmd.OutOrStdout(), "NAME", "FORMAT", "ENABLED", "SCHEDULE", "LAST SYNC", "RESULT", "STORED IN", "ON DISK")
		for _, item := range mirrors {
			table.row(item.Name, item.Format, yesNo(item.Enabled), orDash(item.Schedule, "manual"), when(item.Sync.SuccessAt), orDash(item.Sync.State, "never synced"), item.Location, diskText(m, item))
		}
		return table.Flush()
	}),
}

var mirrorShowCmd = &cobra.Command{
	Use:   "show <name>",
	Short: "Show a mirror's settings, sync state and channels",
	Args:  cobra.ExactArgs(1),
	RunE: withMirrors(func(m *mirror.Manager, cmd *cobra.Command, args []string) error {
		item, err := m.Get(args[0])
		if err != nil {
			return err
		}
		channels, err := m.Channels(item.Name)
		if err != nil {
			return err
		}
		if asJSON, _ := cmd.Flags().GetBool("json"); asJSON {
			return printJSON(cmd.OutOrStdout(), map[string]interface{}{"mirror": item, "channels": channels, "bytes_on_disk": m.Usage(item.Name)})
		}
		out := cmd.OutOrStdout()
		table := newTable(out)
		table.row("Name", item.Name)
		table.row("Enabled", yesNo(item.Enabled))
		table.row("Format", item.Format)
		table.row("Upstreams", strings.Join(item.Upstreams, ", "))
		table.row("Repositories", strings.Join(item.Repositories, ", "))
		if item.Format == mirror.FormatAPT {
			table.row("Components", strings.Join(item.Components, ", "))
		}
		table.row("Architectures", strings.Join(item.Architectures, ", "))
		if item.Format == mirror.FormatPacman {
			table.row("Layout", item.Layout)
		}
		table.row("Check signatures", yesNo(item.VerifySignatures))
		table.row("Schedule", orDash(item.Schedule, "manual only"))
		table.row("Parallel downloads", strconv.Itoa(item.Parallel))
		table.row("Bandwidth limit", limitText(item.BandwidthMbps))
		table.row("Snapshots to keep", keepText(item.KeepSnapshots))
		table.row("Disk space to leave free", fmt.Sprintf("%d GB", item.MinFreeGB))
		table.row("Stored in", item.Location)
		table.row("On disk", diskText(m, item))
		if problem := m.StorageError(item); problem != "" {
			table.row("Storage problem", problem)
		}
		table.row("Last sync", when(item.Sync.SuccessAt))
		table.row("State", orDash(item.Sync.State, "never synced"))
		if item.Sync.Message != "" {
			table.row("Details", item.Sync.Message)
		}
		if err := table.Flush(); err != nil {
			return err
		}
		fmt.Fprintln(out)
		return printChannels(out, channels)
	}),
}

var mirrorRemoveCmd = &cobra.Command{
	Use:   "remove <name>",
	Short: "Remove a mirror and delete everything it downloaded",
	Args:  cobra.ExactArgs(1),
	RunE: withMirrors(func(m *mirror.Manager, cmd *cobra.Command, args []string) error {
		if _, err := m.Get(args[0]); err != nil {
			return err
		}
		if yes, _ := cmd.Flags().GetBool("yes"); !yes {
			return fmt.Errorf("this deletes the mirror and its %s of downloaded files; add --yes to go ahead", mirror.FormatBytes(m.Usage(args[0])))
		}
		force, _ := cmd.Flags().GetBool("force")
		if err := m.Remove(args[0], force); err != nil {
			return err
		}
		fmt.Fprintf(cmd.OutOrStdout(), "Removed mirror %s.\n", args[0])
		return nil
	}),
}

var mirrorPlanCmd = &cobra.Command{
	Use:   "plan <name>",
	Short: "Show what a sync would download, without downloading it",
	Args:  cobra.ExactArgs(1),
	RunE: withMirrors(func(m *mirror.Manager, cmd *cobra.Command, args []string) error {
		item, err := m.Get(args[0])
		if err != nil {
			return err
		}
		ctx, stop := interruptible()
		defer stop()
		preview, err := m.Preview(ctx, item)
		if err != nil {
			return err
		}
		out := cmd.OutOrStdout()
		table := newTable(out)
		table.row("Upstream", preview.Upstream)
		table.row("Packages", strconv.Itoa(preview.Packages))
		table.row("Full size", mirror.FormatBytes(preview.Bytes))
		table.row("To download", fmt.Sprintf("%s in %d files", mirror.FormatBytes(preview.DownloadBytes), preview.DownloadFiles))
		table.row("Free disk space", mirror.FormatBytes(preview.FreeBytes))
		if c := preview.Changes; c != nil {
			table.row("Since the last snapshot", fmt.Sprintf("%d updated, %d added, %d removed", len(c.Changed), len(c.Added), len(c.Removed)))
		}
		if err := table.Flush(); err != nil {
			return err
		}
		for _, notice := range preview.Notices {
			fmt.Fprintf(out, "Note: %s\n", notice)
		}
		if !preview.Fits {
			return fmt.Errorf("there is not enough disk space for this sync while leaving %d GB free", item.MinFreeGB)
		}
		return nil
	}),
}

var mirrorSyncCmd = &cobra.Command{
	Use:   "sync <name>",
	Short: "Sync a mirror from its upstream and create a snapshot if anything changed",
	Long: `Sync a mirror from its upstream. A failed or stopped sync never changes what
your machines see, and the next one carries on from where it stopped.`,
	Args: cobra.ExactArgs(1),
	RunE: withMirrors(func(m *mirror.Manager, cmd *cobra.Command, args []string) error {
		ctx, stop := interruptible()
		defer stop()
		out := cmd.OutOrStdout()
		reporter := newSyncReporter(out)
		result, err := m.Sync(ctx, args[0], reporter.report)
		reporter.finish()
		if errors.Is(err, context.Canceled) {
			return errors.New("the sync was stopped; run it again to carry on from where it stopped")
		}
		if err != nil {
			return err
		}
		for _, notice := range result.Notices {
			fmt.Fprintf(out, "Note: %s\n", notice)
		}
		if !result.Changed {
			fmt.Fprintf(out, "Nothing has changed upstream. The latest snapshot is still %d.\n", result.Snapshot.ID)
			return nil
		}
		fmt.Fprintf(out, "Created snapshot %d with %d packages (%s new).\n", result.Snapshot.ID, result.Snapshot.PackageCount, mirror.FormatBytes(result.Snapshot.NewBytes))
		channels, err := m.Channels(args[0])
		if err != nil {
			return err
		}
		for _, c := range channels {
			if c.SnapshotID == nil {
				fmt.Fprintf(out, "Channel %s is still empty. Fill it with: bootimus mirror promote %s %s\n", c.Name, args[0], c.Name)
			}
		}
		return nil
	}),
}

var mirrorSnapshotsCmd = &cobra.Command{
	Use:   "snapshots <name>",
	Short: "List a mirror's snapshots",
	Args:  cobra.ExactArgs(1),
	RunE: withMirrors(func(m *mirror.Manager, cmd *cobra.Command, args []string) error {
		snapshots, err := m.Snapshots(args[0])
		if err != nil {
			return err
		}
		channels, err := m.Channels(args[0])
		if err != nil {
			return err
		}
		table := newTable(cmd.OutOrStdout(), "SNAPSHOT", "CREATED", "PACKAGES", "SIZE", "NEW", "CHANNELS")
		for _, s := range snapshots {
			var used []string
			for _, c := range channels {
				if c.SnapshotID != nil && *c.SnapshotID == s.ID {
					used = append(used, c.Name)
				}
			}
			table.row(strconv.FormatUint(uint64(s.ID), 10), when(&s.CreatedAt), strconv.Itoa(s.PackageCount), mirror.FormatBytes(s.Bytes), mirror.FormatBytes(s.NewBytes), orDash(strings.Join(used, ", "), "-"))
		}
		return table.Flush()
	}),
}

var mirrorDeleteSnapshotCmd = &cobra.Command{
	Use:   "delete-snapshot <name> <snapshot>",
	Short: "Delete a snapshot that no channel uses, and the packages only it needed",
	Args:  cobra.ExactArgs(2),
	RunE: withMirrors(func(m *mirror.Manager, cmd *cobra.Command, args []string) error {
		id, err := strconv.ParseUint(args[1], 10, 32)
		if err != nil {
			return fmt.Errorf("%q is not a snapshot number", args[1])
		}
		freed, err := m.DeleteSnapshot(args[0], uint(id))
		if err != nil {
			return err
		}
		fmt.Fprintf(cmd.OutOrStdout(), "Deleted snapshot %d and freed %s.\n", id, mirror.FormatBytes(freed))
		return nil
	}),
}

var mirrorCompareCmd = &cobra.Command{
	Use:   "compare <name> <from> [to]",
	Short: "Show which packages differ between two snapshots or channels",
	Long:  `Compare two snapshots. Each side is a snapshot number, a channel name, or "latest", which is the default for the second one.`,
	Example: `  bootimus mirror compare arch stable testing
  bootimus mirror compare arch 3 latest`,
	Args: cobra.RangeArgs(2, 3),
	RunE: withMirrors(func(m *mirror.Manager, cmd *cobra.Command, args []string) error {
		to := "latest"
		if len(args) == 3 {
			to = args[2]
		}
		changes, err := m.Compare(args[0], args[1], to)
		if err != nil {
			return err
		}
		out := cmd.OutOrStdout()
		if asJSON, _ := cmd.Flags().GetBool("json"); asJSON {
			return printJSON(out, changes)
		}
		table := newTable(out)
		for _, c := range changes.Changed {
			table.row("updated", c.Repo, c.Name, c.Arch, c.From+" -> "+c.To)
		}
		for _, c := range changes.Added {
			table.row("added", c.Repo, c.Name, c.Arch, c.To)
		}
		for _, c := range changes.Removed {
			table.row("removed", c.Repo, c.Name, c.Arch, c.From)
		}
		if err := table.Flush(); err != nil {
			return err
		}
		fmt.Fprintf(out, "%d updated, %d added, %d removed\n", len(changes.Changed), len(changes.Added), len(changes.Removed))
		return nil
	}),
}

var mirrorPromoteCmd = &cobra.Command{
	Use:   "promote <name> <channel> [snapshot]",
	Short: "Point a channel at a snapshot, so its machines can install those packages",
	Example: `  bootimus mirror promote arch stable
  bootimus mirror promote arch stable testing
  bootimus mirror promote arch stable 12`,
	Args: cobra.RangeArgs(2, 3),
	RunE: withMirrors(func(m *mirror.Manager, cmd *cobra.Command, args []string) error {
		ref := "latest"
		if len(args) == 3 {
			ref = args[2]
		}
		force, _ := cmd.Flags().GetBool("force")
		channel, err := m.PromoteWith(cmd.Context(), args[0], args[1], ref, force)
		if err != nil {
			return explainBlocked(cmd.OutOrStdout(), err)
		}
		fmt.Fprintf(cmd.OutOrStdout(), "Channel %s now uses snapshot %d.\n", channel.Name, *channel.SnapshotID)
		return nil
	}),
}

var mirrorRollbackCmd = &cobra.Command{
	Use:   "rollback <name> <channel>",
	Short: "Point a channel back at the snapshot it used before",
	Args:  cobra.ExactArgs(2),
	RunE: withMirrors(func(m *mirror.Manager, cmd *cobra.Command, args []string) error {
		force, _ := cmd.Flags().GetBool("force")
		channel, err := m.RollbackWith(cmd.Context(), args[0], args[1], force)
		if err != nil {
			return explainBlocked(cmd.OutOrStdout(), err)
		}
		fmt.Fprintf(cmd.OutOrStdout(), "Channel %s is back on snapshot %d.\n", channel.Name, *channel.SnapshotID)
		return nil
	}),
}

var mirrorChannelCmd = &cobra.Command{
	Use:   "channel",
	Short: "Manage a mirror's channels",
}

var mirrorChannelListCmd = &cobra.Command{
	Use:   "list <name>",
	Short: "List a mirror's channels",
	Args:  cobra.ExactArgs(1),
	RunE: withMirrors(func(m *mirror.Manager, cmd *cobra.Command, args []string) error {
		channels, err := m.Channels(args[0])
		if err != nil {
			return err
		}
		return printChannels(cmd.OutOrStdout(), channels)
	}),
}

var mirrorChannelSetCmd = &cobra.Command{
	Use:   "set <name> <channel>",
	Short: "Add a channel, or change whether it follows new snapshots",
	Long: `Add a channel, or change an existing one. A channel with --follow moves to each
new snapshot as soon as a sync finishes. Without it, the channel only moves when
you promote a snapshot.`,
	Args: cobra.ExactArgs(2),
	RunE: withMirrors(func(m *mirror.Manager, cmd *cobra.Command, args []string) error {
		follow, _ := cmd.Flags().GetBool("follow")
		channel, err := m.SaveChannel(args[0], args[1], follow)
		if err != nil {
			return err
		}
		fmt.Fprintf(cmd.OutOrStdout(), "Saved channel %s.\n", channel.Name)
		return nil
	}),
}

var mirrorChannelDeleteCmd = &cobra.Command{
	Use:   "delete <name> <channel>",
	Short: "Delete a channel; machines using it can no longer install packages from it",
	Args:  cobra.ExactArgs(2),
	RunE: withMirrors(func(m *mirror.Manager, cmd *cobra.Command, args []string) error {
		if err := m.DeleteChannel(args[0], args[1]); err != nil {
			return err
		}
		fmt.Fprintf(cmd.OutOrStdout(), "Deleted channel %s.\n", args[1])
		return nil
	}),
}

var mirrorPruneCmd = &cobra.Command{
	Use:   "prune <name>",
	Short: "Delete old snapshots beyond the number to keep, and any unused or unfinished files",
	Args:  cobra.ExactArgs(1),
	RunE: withMirrors(func(m *mirror.Manager, cmd *cobra.Command, args []string) error {
		freed, err := m.Prune(args[0])
		if err != nil {
			return err
		}
		fmt.Fprintf(cmd.OutOrStdout(), "Freed %s.\n", mirror.FormatBytes(freed))
		return nil
	}),
}

var mirrorClientConfigCmd = &cobra.Command{
	Use:   "client-config <name> [channel]",
	Short: "Print the settings a machine needs to use a mirror",
	Args:  cobra.RangeArgs(1, 2),
	RunE: withMirrors(func(m *mirror.Manager, cmd *cobra.Command, args []string) error {
		item, err := m.Get(args[0])
		if err != nil {
			return err
		}
		channel := "stable"
		if len(args) == 2 {
			channel = args[1]
		}
		address, _ := cmd.Flags().GetString("server")
		if address == "" {
			host := viper.GetString("server_addr")
			if host == "" {
				host = server.GetOutboundIP()
			}
			address = fmt.Sprintf("http://%s:%d", host, viper.GetInt("http_port"))
		}
		if _, err := m.FindSnapshot(item.Name, channel); errors.Is(err, mirror.ErrEmpty) {
			fmt.Fprintf(cmd.ErrOrStderr(), "Warning: %v. Until then, machines get a \"not found\" (404) error.\n", err)
		}
		pins, err := m.Pins(item.Name)
		if err != nil {
			return err
		}
		out := cmd.OutOrStdout()
		for i, file := range mirror.ClientConfig(item, channel, address, pins...) {
			if i > 0 {
				fmt.Fprintln(out)
			}
			fmt.Fprintf(out, "# %s\n# %s\n%s", file.Path, file.Note, file.Content)
		}
		return nil
	}),
}

var mirrorExportCmd = &cobra.Command{
	Use:   "export <name>",
	Short: "Print a mirror's settings as a preset, to share or to add to a distro profile",
	Args:  cobra.ExactArgs(1),
	RunE: withMirrors(func(m *mirror.Manager, cmd *cobra.Command, args []string) error {
		item, err := m.Get(args[0])
		if err != nil {
			return err
		}
		return printJSON(cmd.OutOrStdout(), mirror.ToPreset(item))
	}),
}

func interruptible() (context.Context, context.CancelFunc) {
	return signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
}

type syncReporter struct {
	out      io.Writer
	live     bool
	last     time.Time
	message  string
	occupied bool
}

func newSyncReporter(out io.Writer) *syncReporter {
	file, ok := out.(*os.File)
	return &syncReporter{out: out, live: ok && term.IsTerminal(int(file.Fd()))}
}

func (r *syncReporter) report(s models.PackageSyncStatus) {
	if s.State != mirror.StateRunning && s.State != mirror.StateMoving {
		return
	}
	changed := s.Message != r.message
	if !r.live && !changed && time.Since(r.last) < 15*time.Second {
		return
	}
	line := s.Message
	if s.FilesTotal > 0 {
		line += fmt.Sprintf(": %d of %d files, %s of %s", s.FilesDone, s.FilesTotal, mirror.FormatBytes(s.BytesDone), mirror.FormatBytes(s.BytesTotal))
	}
	if r.live {
		if changed && r.occupied {
			fmt.Fprintln(r.out)
		}
		fmt.Fprintf(r.out, "\r\033[K%s", line)
		r.occupied = true
	} else {
		fmt.Fprintln(r.out, line)
	}
	r.message, r.last = s.Message, time.Now()
}

func (r *syncReporter) finish() {
	if r.occupied {
		fmt.Fprintln(r.out)
	}
}

type table struct {
	*tabwriter.Writer
}

func newTable(out io.Writer, headings ...string) table {
	t := table{tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)}
	if len(headings) > 0 {
		t.row(headings...)
	}
	return t
}

func (t table) row(cells ...string) {
	fmt.Fprintln(t, strings.Join(cells, "\t"))
}

func printChannels(out io.Writer, channels []*models.PackageChannel) error {
	t := newTable(out, "CHANNEL", "SNAPSHOT", "MOVED", "FOLLOWS NEW SNAPSHOTS")
	for _, c := range channels {
		snapshot := "none"
		if c.SnapshotID != nil {
			snapshot = strconv.FormatUint(uint64(*c.SnapshotID), 10)
		}
		t.row(c.Name, snapshot, when(c.MovedAt), yesNo(c.Follow))
	}
	if err := t.Flush(); err != nil {
		return err
	}
	for _, c := range channels {
		if c.Blocked != "" {
			fmt.Fprintf(out, "%s did not move: %s\n", c.Name, c.Blocked)
		}
	}
	return nil
}

func printJSON(out io.Writer, value interface{}) error {
	encoder := json.NewEncoder(out)
	encoder.SetIndent("", "  ")
	encoder.SetEscapeHTML(false)
	return encoder.Encode(value)
}

func yesNo(value bool) string {
	if value {
		return "yes"
	}
	return "no"
}

func orDash(value, empty string) string {
	if value == "" {
		return empty
	}
	return value
}

func when(t *time.Time) string {
	if t == nil || t.IsZero() {
		return "-"
	}
	return t.Local().Format("2006-01-02 15:04")
}

func limitText(mbps int) string {
	if mbps == 0 {
		return "none"
	}
	return fmt.Sprintf("%d Mbit/s", mbps)
}

func keepText(n int) string {
	if n == 0 {
		return "all"
	}
	return strconv.Itoa(n)
}

func init() {
	mirrorShowCmd.Flags().Bool("json", false, "Print as JSON")
	mirrorCompareCmd.Flags().Bool("json", false, "Print as JSON")
	mirrorRemoveCmd.Flags().Bool("yes", false, "Delete the downloaded files without asking")
	mirrorRemoveCmd.Flags().Bool("force", false, "Remove it even if its storage is not available; the files stay behind")
	mirrorLocationAddCmd.Flags().Bool("take-over", false, "Use a folder that another storage location or server used before")
	mirrorLocationSetCmd.Flags().Bool("take-over", false, "Use a folder that does not hold this location's files, and start again with empty mirrors")
	mirrorLocationCmd.AddCommand(mirrorLocationListCmd, mirrorLocationAddCmd, mirrorLocationSetCmd, mirrorLocationRemoveCmd)
	mirrorChannelSetCmd.Flags().Bool("follow", false, "Move this channel to every new snapshot")
	mirrorClientConfigCmd.Flags().String("server", "", "Address machines use to reach this server, such as http://192.168.1.10:8080")
	mirrorChannelCmd.AddCommand(mirrorChannelListCmd, mirrorChannelSetCmd, mirrorChannelDeleteCmd)
	mirrorCmd.AddCommand(mirrorPresetsCmd, newMirrorAddCmd(), newMirrorSetCmd(), mirrorListCmd, mirrorShowCmd, mirrorRemoveCmd,
		mirrorPlanCmd, mirrorSyncCmd, mirrorSnapshotsCmd, mirrorDeleteSnapshotCmd, mirrorCompareCmd, mirrorPromoteCmd,
		mirrorRollbackCmd, mirrorChannelCmd, mirrorPruneCmd, mirrorClientConfigCmd, mirrorExportCmd,
		mirrorLocationCmd, mirrorMoveCmd)
	rootCmd.AddCommand(mirrorCmd)
}
