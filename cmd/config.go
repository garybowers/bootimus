package cmd

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"bootimus/internal/autoinstall"
	"bootimus/internal/configfile"
	"bootimus/internal/storage"
	"bootimus/internal/unattended"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"
	"golang.org/x/term"
)

type configImportFlags struct {
	prune, yes, dryRun, downloadISOs bool
}

func init() {
	rootCmd.AddCommand(newConfigCmd())
}

func newConfigCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "config",
		Short: "Export or import the configuration as one readable YAML file",
		Long: `Save the clients, groups, images, profiles, boot menu and other settings in one
YAML file, for example to keep them in version control, or read them back.

Accounts, API tokens and saved passwords are never in the file. For a full copy
of the server, download a backup under Settings.`,
	}
	cmd.AddCommand(newConfigExportCmd(), newConfigImportCmd())
	return cmd
}

func newConfigExportCmd() *cobra.Command {
	var autoInstall bool
	cmd := &cobra.Command{
		Use:   "export <path>",
		Short: "Save the configuration to a YAML file",
		Long: `Save the configuration to a YAML file at the path you give. An existing file is
replaced once the new one is complete. The server can keep running.`,
		Example: `  bootimus config export /srv/bootimus-config/bootimus-export.yaml`,
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cmd.SilenceUsage = true
			cmd.SilenceErrors = true
			store, err := openStoreUnchanged()
			if err != nil {
				return err
			}
			defer store.Close()
			return exportConfig(cmd.OutOrStdout(), store, args[0], autoInstall)
		},
	}
	cmd.Flags().BoolVar(&autoInstall, "include-auto-install", false, "Include the auto-install files, which can contain passwords")
	return cmd
}

func exportConfig(out io.Writer, store storage.Storage, path string, autoInstall bool) error {
	options := configfile.ExportOptions{AutoInstall: autoInstall}
	if autoInstall {
		library, err := autoinstall.New(dataDir())
		if err != nil {
			return fmt.Errorf("open the auto-install files: %w", err)
		}
		options.Library = library
	}
	document, err := configfile.Export(store, options)
	if err != nil {
		return err
	}
	data, err := document.Marshal()
	if err != nil {
		return err
	}
	mode := os.FileMode(0o644)
	if autoInstall {
		mode = 0o600
	}
	if err := replaceFile(path, data, mode); err != nil {
		return err
	}
	fmt.Fprintf(out, "Saved the configuration to %s\n", path)
	return nil
}

func replaceFile(path string, data []byte, mode os.FileMode) error {
	if target, err := filepath.EvalSymlinks(path); err == nil {
		path = target
	}
	if info, err := os.Stat(path); err == nil {
		if !info.Mode().IsRegular() {
			return fmt.Errorf("%s is not a file; give the path of the file to save", path)
		}
		mode &= info.Mode().Perm()
	}
	temp, err := os.CreateTemp(filepath.Dir(path), ".bootimus-export-*")
	if err != nil {
		return fmt.Errorf("save the configuration: %w", err)
	}
	defer os.Remove(temp.Name())
	_, err = temp.Write(data)
	if err == nil {
		err = temp.Chmod(mode)
	}
	if err == nil {
		err = temp.Sync()
	}
	if closeErr := temp.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = os.Rename(temp.Name(), path)
	}
	if err != nil {
		return fmt.Errorf("save the configuration: %w", err)
	}
	return nil
}

func newConfigImportCmd() *cobra.Command {
	flags := &configImportFlags{}
	cmd := &cobra.Command{
		Use:   "import <path>",
		Short: "Read the configuration from a YAML file",
		Long: `Show what a configuration file would change, then apply it after you confirm.

Passwords saved on this server are kept. Items that are not in the file stay as
they are, unless you add --prune. If anything in the file is wrong, nothing is
changed.

ISOs are not in the file, only their names, checksums and download addresses.
Copy them into the ISO folder, or add --download-isos.`,
		Example: `  bootimus config import bootimus-export.yaml --dry-run
  bootimus config import bootimus-export.yaml`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cmd.SilenceUsage = true
			cmd.SilenceErrors = true
			if viper.GetString("replica.primary_url") != "" {
				return errors.New("this server is a replica; import the configuration on its primary server")
			}
			store, err := openStoreUnchanged()
			if err != nil {
				return err
			}
			defer store.Close()
			return importConfig(cmd, store, args[0], flags)
		},
	}
	cmd.Flags().BoolVar(&flags.prune, "prune", false, "Also delete the items that are not in the file")
	cmd.Flags().BoolVar(&flags.downloadISOs, "download-isos", false, "Let the server download the missing ISOs that have an address")
	cmd.Flags().BoolVar(&flags.dryRun, "dry-run", false, "Only show what would change")
	cmd.Flags().BoolVarP(&flags.yes, "yes", "y", false, "Apply the changes without asking")
	return cmd
}

func importConfig(cmd *cobra.Command, store storage.Storage, path string, flags *configImportFlags) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("read the configuration: %w", err)
	}
	document, err := configfile.Parse(data)
	if err != nil {
		return describeImportError(path, err)
	}
	library, err := autoinstall.New(dataDir())
	if err != nil {
		return fmt.Errorf("open the auto-install files: %w", err)
	}
	options := configfile.ImportOptions{
		Library: library, Vault: unattended.NewVault(dataDir()), ISODir: resolveISODir(), BootloaderSetKnown: bootloaderSetKnown, Prune: flags.prune, DownloadISOs: flags.downloadISOs,
	}
	preview, err := configfile.Import(store, document, options)
	if err != nil {
		return describeImportError(path, err)
	}
	out := cmd.OutOrStdout()
	printImport(out, preview, flags.prune)
	if len(preview.Changes) == 0 && preview.Waiting == 0 {
		printNotes(out, preview.Notes)
		return nil
	}
	if flags.dryRun {
		printNotes(out, preview.Notes)
		fmt.Fprintln(out, "\nNothing was changed.")
		return nil
	}
	if !flags.yes {
		if err := confirmImport(cmd); err != nil {
			return err
		}
	}
	options.Apply, options.Revision = true, preview.Revision
	result, err := configfile.Import(store, document, options)
	if err != nil {
		return describeImportError(path, err)
	}
	fmt.Fprintln(out, "\nThe configuration was imported.")
	if len(result.Touches("schedules"))+len(result.Touches("client_groups"))+len(result.Touches("mirrors")) > 0 {
		fmt.Fprintln(out, "If Bootimus is running, restart it so that the schedules and mirrors use the new settings.")
	}
	printNotes(out, result.Notes)
	if flags.downloadISOs && result.Requested > 0 {
		fmt.Fprintf(out, "\nISOs to prepare: %d. Bootimus does this in the background while it is running; Jobs in the admin interface shows the progress.\n", result.Requested)
	}
	return nil
}

func describeImportError(path string, err error) error {
	var invalid *configfile.InvalidError
	if !errors.As(err, &invalid) {
		return err
	}
	lines := []string{fmt.Sprintf("%s was not imported, and nothing was changed:", path)}
	for _, problem := range invalid.Problems {
		lines = append(lines, "  "+problem.String())
	}
	return errors.New(strings.Join(lines, "\n"))
}

func confirmImport(cmd *cobra.Command) error {
	if !term.IsTerminal(int(os.Stdin.Fd())) {
		return errors.New("nothing was changed; add --yes to apply these changes")
	}
	fmt.Fprint(cmd.OutOrStdout(), "\nType yes to apply these changes: ")
	answer, err := bufio.NewReader(cmd.InOrStdin()).ReadString('\n')
	if err != nil || strings.TrimSpace(strings.ToLower(answer)) != "yes" {
		return errors.New("nothing was changed")
	}
	return nil
}

func printImport(out io.Writer, result *configfile.Result, prune bool) {
	if len(result.Changes) == 0 {
		fmt.Fprintln(out, "This server already matches the file.")
	} else {
		fmt.Fprintf(out, "%d to add, %d to change, %d to delete\n",
			result.Count(configfile.ActionAdd), result.Count(configfile.ActionChange), result.Count(configfile.ActionDelete))
	}
	section := ""
	for _, change := range result.Changes {
		if change.Section != section {
			section = change.Section
			fmt.Fprintf(out, "\n%s\n", section)
		}
		fmt.Fprintf(out, "  %-7s %s\n", change.Action, itemName(change.Item))
		for _, field := range change.Fields {
			if field.Long {
				fmt.Fprintf(out, "            %s: new text\n", field.Field)
				continue
			}
			fmt.Fprintf(out, "            %s: %s -> %s\n", field.Field, orDash(field.From, "(empty)"), orDash(field.To, "(empty)"))
		}
	}
	if len(result.Extra) > 0 && !prune {
		fmt.Fprintln(out, "\nNot in the file, and left as they are (add --prune to delete them):")
		for _, item := range result.Extra {
			fmt.Fprintf(out, "  %s: %s\n", item.Section, itemName(item))
		}
	}
	if len(result.Kept) > 0 {
		fmt.Fprintln(out, "\nNot in the file, but never deleted by an import:")
		for _, item := range result.Kept {
			fmt.Fprintf(out, "  %s: %s\n", item.Section, itemName(item))
		}
	}
}

func itemName(item configfile.Item) string {
	if item.Name == item.Key {
		return item.Key
	}
	return fmt.Sprintf("%s (%s)", item.Name, item.Key)
}

func printNotes(out io.Writer, notes []configfile.Note) {
	if len(notes) == 0 {
		return
	}
	fmt.Fprintln(out, "\nNeeds attention afterwards:")
	for _, note := range notes {
		fmt.Fprintf(out, "  %s\n", note.Message)
	}
}

func bootloaderSetKnown(name string) bool {
	sets, err := allSets()
	if err != nil {
		return false
	}
	for _, set := range sets {
		if set.name == name {
			return true
		}
	}
	return false
}
