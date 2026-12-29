package mirror

import (
	"fmt"
	"strings"

	"bootimus/internal/models"
)

type ClientFile struct {
	Path    string `json:"path"`
	Content string `json:"content"`
	Note    string `json:"note,omitempty"`
}

func ClientConfig(m *models.PackageMirror, channel, serverURL string, pins ...*models.PackagePin) []ClientFile {
	base := strings.TrimRight(serverURL, "/") + URLPrefix + m.Name + "/" + channel
	switch m.Format {
	case FormatPacman:
		return pacmanClient(m, base)
	case FormatAPT:
		files := aptClient(m, base)
		if held := aptPreferences(m, pinsOf(pins, channel)); held != nil {
			files = append(files, *held)
		}
		return files
	case FormatRPM:
		return rpmClient(m, base)
	}
	return nil
}

func pacmanClient(m *models.PackageMirror, base string) []ClientFile {
	server := "Server = " + base + strings.TrimSuffix("/"+expand(m.Layout, "$repo", "$arch"), "/.") + "\n"
	var sections strings.Builder
	for _, repo := range m.Repositories {
		fmt.Fprintf(&sections, "[%s]\nInclude = /etc/pacman.d/mirrorlist\n\n", repo)
	}
	return []ClientFile{
		{
			Path:    "/etc/pacman.d/mirrorlist",
			Content: server,
			Note:    "Remove the other Server lines. After a roll back, run pacman -Syuu to downgrade.",
		},
		{
			Path:    "/etc/pacman.conf",
			Content: strings.TrimSuffix(sections.String(), "\n"),
			Note:    "These repositories must be enabled. Most are already there on a normal installation.",
		},
	}
}

func aptClient(m *models.PackageMirror, base string) []ClientFile {
	groups := map[bool][]string{}
	for _, suite := range m.Repositories {
		flat := strings.HasSuffix(suite, "/")
		groups[flat] = append(groups[flat], suite)
	}
	var archs []string
	types := "deb"
	for _, arch := range m.Architectures {
		switch arch {
		case "source":
			types = "deb deb-src"
		case "all":
		default:
			archs = append(archs, arch)
		}
	}
	var out strings.Builder
	for _, flat := range []bool{false, true} {
		if len(groups[flat]) == 0 {
			continue
		}
		if out.Len() > 0 {
			out.WriteString("\n")
		}
		fmt.Fprintf(&out, "Types: %s\nURIs: %s/\nSuites: %s\n", types, base, strings.Join(groups[flat], " "))
		if !flat {
			fmt.Fprintf(&out, "Components: %s\n", strings.Join(m.Components, " "))
		}
		if len(archs) > 0 {
			fmt.Fprintf(&out, "Architectures: %s\n", strings.Join(archs, " "))
		}
		if m.ClientKey != "" {
			fmt.Fprintf(&out, "Signed-By: %s\n", m.ClientKey)
		}
		out.WriteString("Check-Valid-Until: no\n")
	}
	note := "Remove or disable the distribution's own entries for the same suites. Check-Valid-Until is off because a held-back index can be older than its expiry date; signatures are still checked."
	if m.ClientKey == "" {
		note += " Add a Signed-By line with the repository's signing key, unless the machine already trusts it."
	}
	return []ClientFile{{Path: "/etc/apt/sources.list.d/" + m.Name + ".sources", Content: out.String(), Note: note}}
}

func rpmClient(m *models.PackageMirror, base string) []ClientFile {
	var out strings.Builder
	for i, repo := range m.Repositories {
		if i > 0 {
			out.WriteString("\n")
		}
		id := m.Name
		if len(m.Repositories) > 1 {
			id += "-" + strings.ToLower(strings.Trim(strings.NewReplacer("/", "-", "{arch}", "").Replace(repo), "-"))
		}
		fmt.Fprintf(&out, "[%s]\nname=%s (Bootimus)\nbaseurl=%s/\nenabled=1\ngpgcheck=1\n", id, id, base+strings.TrimSuffix("/"+expand(repo, "", "$basearch"), "/."))
		if m.ClientKey != "" {
			fmt.Fprintf(&out, "gpgkey=%s\n", m.ClientKey)
		}
	}
	note := "Disable the distribution's own repositories that this replaces."
	if m.ClientKey == "" {
		note += " Add a gpgkey line, unless the machine already trusts the packager's key."
	}
	return []ClientFile{{Path: "/etc/yum.repos.d/" + m.Name + ".repo", Content: out.String(), Note: note}}
}
