package cmd

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/user"
	"strings"

	"bootimus/internal/mirror"

	"github.com/spf13/cobra"
)

const maxListedProblems = 20

func packageRefs(args []string) []mirror.PackageRef {
	refs := make([]mirror.PackageRef, 0, len(args))
	for _, arg := range args {
		name, version, _ := strings.Cut(arg, "=")
		refs = append(refs, mirror.PackageRef{Name: name, Version: version})
	}
	return refs
}

func operator() string {
	if name := os.Getenv("SUDO_USER"); name != "" {
		return name
	}
	if current, err := user.Current(); err == nil {
		return current.Username
	}
	return ""
}

func printReport(out io.Writer, report *mirror.PinReport) error {
	changes := newTable(out)
	for _, c := range report.Changes {
		from := orDash(c.From, "new")
		changes.row(c.Channel, c.Name, c.Arch, from+" -> "+c.To)
	}
	if err := changes.Flush(); err != nil {
		return err
	}
	for _, note := range report.Notes {
		fmt.Fprintf(out, "Note: %s.\n", note)
	}
	if report.Unchecked > 0 {
		fmt.Fprintf(out, "Note: %d packages were not checked for the libraries inside them.\n", report.Unchecked)
	}
	for i, p := range report.Problems {
		if i == maxListedProblems {
			fmt.Fprintf(out, "... and %d more problems\n", len(report.Problems)-i)
			break
		}
		fmt.Fprintf(out, "Problem: %s\n", problemText(p))
	}
	return nil
}

func problemText(p mirror.Problem) string {
	text := fmt.Sprintf("%s %s needs %s, which it would no longer find because of %s", p.Package, p.Version, p.Needs, p.Because)
	switch p.Kind {
	case mirror.ProblemMissing:
		text = fmt.Sprintf("%s %s needs %s, which the channel does not have", p.Package, p.Version, p.Needs)
	case mirror.ProblemConflict:
		text = fmt.Sprintf("%s %s does not work together with %s", p.Package, p.Version, p.Needs)
	}
	if p.Suggest != nil && p.Suggest.Version != "" {
		text += fmt.Sprintf(" (add %s=%s)", p.Suggest.Name, p.Suggest.Version)
	}
	return text
}

func explainBlocked(out io.Writer, err error) error {
	var blocked *mirror.BlockedError
	if !errors.As(err, &blocked) {
		return err
	}
	if printed := printReport(out, blocked.Report); printed != nil {
		return printed
	}
	return fmt.Errorf("%w. Nothing was changed", err)
}

func newMirrorPinCmd(kind string) *cobra.Command {
	var req mirror.PinRequest
	cmd := &cobra.Command{
		Use:   "hold <name> <package>[=version]...",
		Short: "Keep packages at a version, whatever later syncs bring",
		Long: `Keep packages at a version on one or more channels. Without a version, each
package stays at the one the channel has now. An older version comes from an
earlier snapshot or from the distribution's archive.

Bootimus checks that nothing else in the channel needs the newer version. For
apt mirrors the hold becomes part of the machine setup instead, because apt
machines only accept package lists signed by the distribution.`,
		Example: `  bootimus mirror hold arch linux-firmware-atheros=20261124-1 --note "Wi-Fi drops"
  bootimus mirror hold fedora kernel --channel stable
  bootimus mirror hold arch icu --with-needed --dry-run`,
	}
	action := "Holding"
	if kind == mirror.PinApprove {
		action = "Approved"
		cmd = &cobra.Command{
			Use:   "approve <name> <package>[=version]...",
			Short: "Release single packages to a channel without moving the rest of it",
			Long: `Release tested packages to a channel, and leave everything else in it as it
is. Without a version, each package comes from the newest snapshot. An approval
ends by itself once the channel moves to a snapshot that includes it.

This works with pacman and rpm mirrors.`,
			Example: `  bootimus mirror approve arch firefox --note "Tested by QA"
  bootimus mirror approve fedora openssl-libs --with-needed`,
		}
	}
	cmd.Args = cobra.MinimumNArgs(2)
	cmd.RunE = withMirrors(func(m *mirror.Manager, cmd *cobra.Command, args []string) error {
		req.Kind, req.Packages, req.By = kind, packageRefs(args[1:]), operator()
		if len(req.Channels) == 0 {
			channels, err := m.Channels(args[0])
			if err != nil {
				return err
			}
			for _, c := range channels {
				if kind == mirror.PinHold || c.Name == "stable" {
					req.Channels = append(req.Channels, c.Name)
				}
			}
		}
		ctx, stop := interruptible()
		defer stop()
		out := cmd.OutOrStdout()
		report, err := m.Pin(ctx, args[0], req)
		if err != nil {
			err = explainBlocked(out, err)
			var blocked *mirror.BlockedError
			if errors.As(err, &blocked) {
				return fmt.Errorf("%w. Add --with-needed to include what they need, or --force to go ahead anyway", err)
			}
			return err
		}
		if err := printReport(out, report); err != nil {
			return err
		}
		if req.Check {
			fmt.Fprintln(out, "This was only a check. Nothing was changed.")
			return nil
		}
		names := make([]string, 0, len(report.Packages))
		for _, p := range report.Packages {
			names = append(names, p.Name+" "+p.Version)
		}
		fmt.Fprintf(out, "%s in %s: %s\n", action, strings.Join(req.Channels, ", "), strings.Join(names, ", "))
		item, err := m.Get(args[0])
		if err != nil {
			return err
		}
		if kind == mirror.PinHold {
			fmt.Fprintln(out, holdAdvice(item.Format, item.Name))
		}
		return nil
	})
	flags := cmd.Flags()
	flags.StringSliceVar(&req.Channels, "channel", nil, map[string]string{mirror.PinHold: "Channels to hold them in (default: all)", mirror.PinApprove: "Channels to release them to (default: stable)"}[kind])
	flags.StringVar(&req.Note, "note", "", "Why, for whoever looks at this later")
	flags.BoolVar(&req.Complete, "with-needed", false, "Add the other packages these need")
	flags.BoolVar(&req.Check, "dry-run", false, "Only check what would happen")
	flags.BoolVar(&req.Force, "force", false, "Go ahead even if other packages would miss something they need")
	return cmd
}

func holdAdvice(format, name string) string {
	switch format {
	case mirror.FormatPacman:
		return "Machines that already have a newer version go back with: pacman -Syuu"
	case mirror.FormatRPM:
		return "Machines that already have a newer version go back with: dnf distro-sync"
	}
	return fmt.Sprintf("Copy the new settings to your machines: bootimus mirror client-config %s", name)
}

var mirrorUnholdCmd = &cobra.Command{
	Use:     "unhold <name> <package>...",
	Aliases: []string{"unapprove"},
	Short:   "Stop holding packages, or withdraw their approval",
	Args:    cobra.MinimumNArgs(2),
	RunE: withMirrors(func(m *mirror.Manager, cmd *cobra.Command, args []string) error {
		wanted, _ := cmd.Flags().GetStringSlice("channel")
		force, _ := cmd.Flags().GetBool("force")
		pins, err := m.Pins(args[0])
		if err != nil {
			return err
		}
		found := map[string][]string{}
		var order []string
		for _, pin := range pins {
			if !contains(args[1:], pin.Name) || (len(wanted) > 0 && !contains(wanted, pin.Channel)) {
				continue
			}
			if found[pin.Channel] == nil {
				order = append(order, pin.Channel)
			}
			found[pin.Channel] = append(found[pin.Channel], pin.Name)
		}
		if len(order) == 0 {
			return errors.New("none of these packages are held or approved there (run \"bootimus mirror holds\")")
		}
		ctx, stop := interruptible()
		defer stop()
		out := cmd.OutOrStdout()
		for _, channel := range order {
			if err := m.Unpin(ctx, args[0], channel, found[channel], force); err != nil {
				return explainBlocked(out, err)
			}
			fmt.Fprintf(out, "%s follows the snapshots again for %s.\n", channel, strings.Join(found[channel], ", "))
		}
		return nil
	}),
}

func contains(list []string, value string) bool {
	for _, item := range list {
		if item == value {
			return true
		}
	}
	return false
}

var mirrorHoldsCmd = &cobra.Command{
	Use:   "holds <name>",
	Short: "List the held and approved packages",
	Args:  cobra.ExactArgs(1),
	RunE: withMirrors(func(m *mirror.Manager, cmd *cobra.Command, args []string) error {
		pins, err := m.Pins(args[0])
		if err != nil {
			return err
		}
		if asJSON, _ := cmd.Flags().GetBool("json"); asJSON {
			return printJSON(cmd.OutOrStdout(), pins)
		}
		if len(pins) == 0 {
			fmt.Fprintln(cmd.OutOrStdout(), "No packages are held or approved.")
			return nil
		}
		table := newTable(cmd.OutOrStdout(), "CHANNEL", "PACKAGE", "VERSION", "KIND", "NEWEST", "SINCE", "BY", "NOTE")
		for _, pin := range pins {
			kind := map[string]string{mirror.PinHold: "held", mirror.PinApprove: "approved"}[pin.Kind]
			table.row(pin.Channel, pin.Name, pin.Version, kind, orDash(pin.Newest, "gone"), when(&pin.CreatedAt), orDash(pin.CreatedBy, "-"), pin.Note)
		}
		return table.Flush()
	}),
}

var mirrorVersionsCmd = &cobra.Command{
	Use:   "versions <name> <package>",
	Short: "List the versions of a package that you can hold",
	Args:  cobra.ExactArgs(2),
	RunE: withMirrors(func(m *mirror.Manager, cmd *cobra.Command, args []string) error {
		ctx, stop := interruptible()
		defer stop()
		found, err := m.PackageVersions(ctx, args[0], args[1])
		if err != nil {
			return err
		}
		if asJSON, _ := cmd.Flags().GetBool("json"); asJSON {
			return printJSON(cmd.OutOrStdout(), found)
		}
		table := newTable(cmd.OutOrStdout(), "VERSION", "COMES FROM", "CHANNELS")
		for _, v := range found.Versions {
			source := "archive"
			if v.Snapshot != 0 {
				source = fmt.Sprintf("snapshot %d", v.Snapshot)
			}
			var used []string
			for _, channel := range []string{"testing", "stable"} {
				if found.Channels[channel] == v.Version {
					used = append(used, channel)
				}
			}
			for channel, version := range found.Channels {
				if version == v.Version && channel != "testing" && channel != "stable" {
					used = append(used, channel)
				}
			}
			table.row(v.Version, source, orDash(strings.Join(used, ", "), "-"))
		}
		if err := table.Flush(); err != nil {
			return err
		}
		if found.ArchiveError != "" {
			fmt.Fprintf(cmd.ErrOrStderr(), "Warning: %s\n", found.ArchiveError)
		}
		return nil
	}),
}

func init() {
	mirrorHoldsCmd.Flags().Bool("json", false, "Print as JSON")
	mirrorVersionsCmd.Flags().Bool("json", false, "Print as JSON")
	mirrorUnholdCmd.Flags().StringSlice("channel", nil, "Channels to do this in (default: all)")
	mirrorUnholdCmd.Flags().Bool("force", false, "Go ahead even if other packages would miss something they need")
	mirrorPromoteCmd.Flags().Bool("force", false, "Promote even if held packages would leave others without something they need")
	mirrorRollbackCmd.Flags().Bool("force", false, "Go back even if held packages would leave others without something they need")
	mirrorCmd.AddCommand(newMirrorPinCmd(mirror.PinHold), newMirrorPinCmd(mirror.PinApprove), mirrorUnholdCmd, mirrorHoldsCmd, mirrorVersionsCmd)
}
