package cmd

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"

	"bootimus/internal/autoinstall"
	"bootimus/internal/models"
	"bootimus/internal/storage"
	"bootimus/internal/unattended"

	"github.com/spf13/cobra"
	"github.com/spf13/viper"
	"golang.org/x/term"
)

const installsListed = 100

type installFlags struct {
	profile, image, disk, hostname string
	start, yes                     bool
}

func installOrders(store storage.Storage) *unattended.Orders {
	library, err := autoinstall.New(dataDir())
	if err != nil {
		library = nil
	}
	return &unattended.Orders{
		Store: store, ISODir: resolveISODir(), Library: library, Vault: unattended.NewVault(dataDir()),
		ServerURL: fmt.Sprintf("http://%s:%d", orDash(viper.GetString("server_addr"), "localhost"), viper.GetInt("http_port")),
	}
}

func newInstallCmd() *cobra.Command {
	flags := &installFlags{}
	cmd := &cobra.Command{
		Use:   "install <machine>...",
		Short: "Install an operating system on machines without touching them",
		Long: `Install an operating system once on the machines you name, by client name or MAC
address, with the settings of a deployment profile. Each machine is erased.

The install starts the next time the machine boots from the network. With
--start, Bootimus restarts it through its remote management, or wakes it up.
Each command installs a machine once; it does not install again by itself.`,
		Example: `  bootimus install web-01 web-02 --profile web-servers --start
  bootimus install 52:54:00:12:34:56 --profile lab --image rocky-10.iso --disk /dev/sda
  bootimus install list
  bootimus install cancel 12`,
		Args: cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cmd.SilenceUsage = true
			cmd.SilenceErrors = true
			store := openStore()
			defer store.Close()
			return runInstall(cmd, store, args, flags)
		},
	}
	cmd.Flags().StringVar(&flags.profile, "profile", "", "Deployment profile to use (default: the one each machine already has)")
	cmd.Flags().StringVar(&flags.image, "image", "", "File name of the image to install (default: the profile's)")
	cmd.Flags().StringVar(&flags.disk, "disk", "", "Disk to erase and install on, for one machine, such as /dev/sda, or 0 on Windows")
	cmd.Flags().StringVar(&flags.hostname, "hostname", "", "Hostname, for one machine (default: the client name)")
	cmd.Flags().BoolVar(&flags.start, "start", false, "Restart or wake the machines now")
	cmd.Flags().BoolVarP(&flags.yes, "yes", "y", false, "Do not ask for confirmation")
	cmd.AddCommand(installListCmd, installCancelCmd, newInstallFileCmd())
	return cmd
}

func runInstall(cmd *cobra.Command, store storage.Storage, args []string, flags *installFlags) error {
	if len(args) > 1 && (flags.disk != "" || flags.hostname != "") {
		return errors.New("--disk and --hostname only work with one machine")
	}
	clients, err := findClients(store, args)
	if err != nil {
		return err
	}
	var profileID uint
	if flags.profile != "" {
		if profileID, err = findProfile(store, flags.profile); err != nil {
			return err
		}
	}
	if !flags.yes {
		if err := confirmInstall(cmd, clients); err != nil {
			return err
		}
	}
	orders := installOrders(store)
	table := newTable(cmd.OutOrStdout(), "MACHINE", "ID", "IMAGE", "PROFILE", "RESULT")
	failed := 0
	for _, client := range clients {
		name := orDash(client.Name, client.MACAddress)
		record, err := orders.Place(unattended.Request{
			MAC: client.MACAddress, ProfileID: profileID, Image: flags.image, Disk: flags.disk, Hostname: flags.hostname, RequestedBy: "command line",
		})
		if err != nil {
			failed++
			table.row(name, "-", "-", "-", err.Error())
			continue
		}
		result := "starts at the next network boot"
		if flags.start {
			started, err := orders.Start(cmd.Context(), client.MACAddress, viper.GetString("wol_broadcast_addr"))
			switch {
			case err != nil:
				result = "ready, but not started: " + err.Error()
			case started == unattended.StartedWake:
				result = "wake-up packet sent; restart the machine if it is already on"
			default:
				result = strings.ReplaceAll(started, "_", " ")
			}
		}
		table.row(name, strconv.FormatUint(uint64(record.ID), 10), record.ImageName, orDash(record.ProfileName, "-"), result)
	}
	if err := table.Flush(); err != nil {
		return err
	}
	if failed > 0 {
		return fmt.Errorf("%d of %d machines cannot be installed", failed, len(clients))
	}
	return nil
}

func findClients(store storage.Storage, names []string) ([]*models.Client, error) {
	all, err := store.ListClients()
	if err != nil {
		return nil, err
	}
	var found []*models.Client
	seen := map[string]bool{}
	for _, name := range names {
		var matches []*models.Client
		for _, client := range all {
			if client.MACAddress == autoinstall.NormaliseMAC(name) || strings.EqualFold(client.Name, name) {
				matches = append(matches, client)
			}
		}
		switch {
		case len(matches) == 0:
			return nil, fmt.Errorf("there is no client called %s", name)
		case len(matches) > 1:
			return nil, fmt.Errorf("%d clients are called %s; use the MAC address", len(matches), name)
		}
		if !seen[matches[0].MACAddress] {
			seen[matches[0].MACAddress] = true
			found = append(found, matches[0])
		}
	}
	return found, nil
}

func findProfile(store storage.Storage, name string) (uint, error) {
	profiles, err := store.ListDeploymentProfiles()
	if err != nil {
		return 0, err
	}
	for _, profile := range profiles {
		if strings.EqualFold(profile.Name, name) {
			return profile.ID, nil
		}
	}
	return 0, fmt.Errorf("there is no deployment profile called %s", name)
}

func confirmInstall(cmd *cobra.Command, clients []*models.Client) error {
	if !term.IsTerminal(int(os.Stdin.Fd())) {
		return errors.New("this erases the machines; add --yes to confirm")
	}
	out := cmd.OutOrStdout()
	fmt.Fprintln(out, "This erases the disk of:")
	for _, client := range clients {
		fmt.Fprintf(out, "  %s  %s\n", client.MACAddress, client.Name)
	}
	fmt.Fprint(out, "Type yes to continue: ")
	answer, err := bufio.NewReader(cmd.InOrStdin()).ReadString('\n')
	if err != nil || strings.TrimSpace(strings.ToLower(answer)) != "yes" {
		return errors.New("nothing was changed")
	}
	return nil
}

var installListCmd = &cobra.Command{
	Use:   "list",
	Short: "List recent unattended installs",
	Args:  cobra.NoArgs,
	RunE: func(cmd *cobra.Command, args []string) error {
		cmd.SilenceUsage = true
		cmd.SilenceErrors = true
		store := openStore()
		defer store.Close()
		records, err := store.ListInstallRecords("", installsListed)
		if err != nil {
			return err
		}
		if asJSON, _ := cmd.Flags().GetBool("json"); asJSON {
			return printJSON(cmd.OutOrStdout(), records)
		}
		if len(records) == 0 {
			fmt.Fprintln(cmd.OutOrStdout(), "There are no unattended installs yet.")
			return nil
		}
		names := map[string]string{}
		if clients, err := store.ListClients(); err == nil {
			for _, client := range clients {
				names[client.MACAddress] = client.Name
			}
		}
		table := newTable(cmd.OutOrStdout(), "ID", "MACHINE", "IMAGE", "PROFILE", "STATE", "STARTED", "FINISHED", "MESSAGE")
		for _, record := range records {
			table.row(strconv.FormatUint(uint64(record.ID), 10), orDash(names[record.MACAddress], record.MACAddress), record.ImageName,
				orDash(record.ProfileName, "-"), record.State, when(record.InstallingAt), when(record.FinishedAt), orDash(record.Message, "-"))
		}
		return table.Flush()
	},
}

var installCancelCmd = &cobra.Command{
	Use:   "cancel <id>",
	Short: "Cancel an install that has not finished",
	Long: `Cancel an install. One that is waiting does not start any more. Cancelling one
that is already running only stops tracking it; the machine carries on.`,
	Args: cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		cmd.SilenceUsage = true
		cmd.SilenceErrors = true
		id, err := strconv.ParseUint(args[0], 10, 32)
		if err != nil {
			return fmt.Errorf("%q is not an install ID; see \"bootimus install list\"", args[0])
		}
		store := openStore()
		defer store.Close()
		record, err := installOrders(store).Cancel(uint(id), "command line")
		if err != nil {
			return err
		}
		fmt.Fprintf(cmd.OutOrStdout(), "Cancelled the install of %s on %s.\n", record.ImageName, record.MACAddress)
		return nil
	},
}

func init() {
	installListCmd.Flags().Bool("json", false, "Print as JSON")
	rootCmd.AddCommand(newInstallCmd())
}
