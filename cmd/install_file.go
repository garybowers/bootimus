package cmd

import (
	"errors"
	"fmt"
	"os"

	"bootimus/internal/autoinstall"
	"bootimus/internal/storage"
	"bootimus/internal/unattended"

	"github.com/spf13/cobra"
)

type installFileFlags struct {
	image, firmware, save, output string
	force                         bool
}

func newInstallFileCmd() *cobra.Command {
	flags := &installFileFlags{}
	cmd := &cobra.Command{
		Use:   "file <profile>",
		Short: "Write the settings of a deployment profile as a complete answer file",
		Long: `Write a complete answer file from the install settings of a deployment profile.
It is printed, unless --save puts it in the auto-install library or --output
writes it somewhere else. A saved file can be edited in the web interface, by
its settings or as raw text.

A Linux file holds password hashes. A Windows file holds passwords that can be
read. Machines fetch files from the library without signing in.`,
		Example: `  bootimus install file web-servers --save web.cfg
  bootimus install file desktops --image win11.iso --firmware bios --output autounattend.xml`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cmd.SilenceUsage = true
			cmd.SilenceErrors = true
			store := openStore()
			defer store.Close()
			return writeInstallFile(cmd, store, installOrders(store), args[0], flags)
		},
	}
	cmd.Flags().StringVar(&flags.image, "image", "", "File name of the image the file is for (default: the profile's)")
	cmd.Flags().StringVar(&flags.firmware, "firmware", "", "For Windows, uefi or bios (default: uefi)")
	cmd.Flags().StringVar(&flags.save, "save", "", "Save it in the auto-install library under this name")
	cmd.Flags().StringVar(&flags.output, "output", "", "Write it to this path")
	cmd.Flags().BoolVar(&flags.force, "force", false, "Replace a file that already exists")
	cmd.MarkFlagsMutuallyExclusive("save", "output")
	return cmd
}

func writeInstallFile(cmd *cobra.Command, store storage.Storage, orders *unattended.Orders, name string, flags *installFileFlags) error {
	id, err := findProfile(store, name)
	if err != nil {
		return err
	}
	profile, err := store.GetDeploymentProfile(id)
	if err != nil {
		return err
	}
	if profile.Setup == nil {
		return fmt.Errorf("the profile %s has no install settings", profile.Name)
	}
	filename := orDash(flags.image, profile.ImageFilename)
	if filename == "" {
		return errors.New("name the image with --image; the profile does not name one")
	}
	image, err := store.GetImage(filename)
	if err != nil {
		return fmt.Errorf("the image %s was not found", filename)
	}
	file, err := orders.AnswerFile(profile.Setup, image, flags.firmware)
	if err != nil {
		return err
	}
	switch {
	case flags.save != "":
		err = saveInstallFile(orders, file, flags)
	case flags.output != "":
		mode := os.O_WRONLY | os.O_CREATE | os.O_EXCL
		if flags.force {
			mode = os.O_WRONLY | os.O_CREATE | os.O_TRUNC
		}
		var out *os.File
		if out, err = os.OpenFile(flags.output, mode, 0o600); err == nil {
			_, err = out.WriteString(file.Generated)
			err = errors.Join(err, out.Close())
		}
	default:
		_, err = fmt.Fprint(cmd.OutOrStdout(), file.Generated)
	}
	if err != nil {
		return err
	}
	switch file.Secrets() {
	case unattended.SecretsHashed:
		fmt.Fprintln(cmd.ErrOrStderr(), "Warning: this file holds password hashes.")
	case unattended.SecretsPasswords:
		fmt.Fprintln(cmd.ErrOrStderr(), "Warning: this file holds passwords or a product key that can be read.")
	}
	return nil
}

func saveInstallFile(orders *unattended.Orders, file *unattended.AnswerFile, flags *installFileFlags) error {
	if orders.Library == nil {
		return errors.New("the auto-install library is not available")
	}
	if err := file.CheckName(file.Distro, flags.save); err != nil {
		return err
	}
	if _, err := orders.Library.Read(file.Distro, flags.save); err == nil && !flags.force {
		return fmt.Errorf("%s/%s already exists; use --force to replace it", file.Distro, flags.save)
	} else if err != nil && !errors.Is(err, autoinstall.ErrNotFound) {
		return err
	}
	state, err := file.Seal(orders.Vault)
	if err != nil {
		return err
	}
	if err := orders.Library.Write(file.Distro, flags.save, file.Generated); err != nil {
		return err
	}
	return orders.Library.WriteSettings(file.Distro, flags.save, autoinstall.Settings{State: state, Secrets: file.Secrets()})
}
