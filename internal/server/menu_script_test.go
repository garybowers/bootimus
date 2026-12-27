package server

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"bootimus/internal/menulayout"
	"bootimus/internal/models"
	"bootimus/internal/storage/storagetest"
)

func scriptSection(script, label string) string {
	_, rest, _ := strings.Cut(script, "\n:"+label+"\n")
	section, _, _ := strings.Cut(rest, "\n:")
	return section
}

func TestMenuNamesAreNotInterpreted(test *testing.T) {
	const name = "Lab ${net0/mac} && reboot || shell ; exit #1"
	const shown = "Lab $ {net0/mac} & reboot | shell , exit 1"
	for _, arranged := range []bool{false, true} {
		env := newLayoutEnv(test)
		target := &models.SANTarget{Name: name, URI: "iscsi:192.0.2.9::::disk0"}
		env.must(env.store.CreateSANTarget(target))
		env.client("02:00:00:00:00:0b", func(client *models.Client) { client.SANTargetID = &target.ID })
		env.must(env.store.SaveBootTool(&models.BootTool{Name: "lab", DisplayName: name, Custom: true, Enabled: true, Downloaded: true, KernelPath: "tool.efi", BootMethod: "chain"}))
		outer := env.group(name, nil)
		inner := env.group(name, outer)
		for i, group := range []*models.ImageGroup{nil, outer, inner} {
			env.image(fmt.Sprintf("image%d", i), group, func(image *models.Image) { image.Name = name })
		}
		env.theme(func(theme *models.MenuTheme) {
			theme.Title = name
			if arranged {
				theme.MenuEntries = models.StringSlice{menulayout.GroupKey(outer.ID), "local"}
			}
		})
		script := env.script("02:00:00:00:00:0b", 0, bootMenuAccess{})
		if strings.Contains(script, "${net0/mac}") || strings.Contains(script, "&& reboot") || strings.Contains(script, "|| shell") || strings.Contains(script, "; exit") || strings.Contains(script, "#1") {
			test.Errorf("arranged %t: a name reaches iPXE as a command:\n%s", arranged, script)
		}
		if strings.Count(script, shown) < 12 {
			test.Errorf("arranged %t: names are missing from the menu:\n%s", arranged, script)
		}
	}
}

func TestLockedMenuNamesAreNotInterpreted(test *testing.T) {
	server, store, _ := newBootAuthServer(test, true)
	if err := store.CreateImage(&models.Image{Name: "Kiosk ; reboot #1", Filename: "kiosk.iso", Enabled: true, Public: true, BootMenuExempt: true}); err != nil {
		test.Fatal(err)
	}
	items, _, err := server.lockedMenuImages(bootTestMAC)
	if err != nil || !strings.Contains(items, "Kiosk , reboot 1") {
		test.Fatalf("locked menu: %q %v", items, err)
	}
}

func TestFailedDiskImageBootReturnsToTheMenu(test *testing.T) {
	env := newLayoutEnv(test)
	image := env.image("image", nil, nil)
	for name, script := range map[string]string{
		"menu":  env.script(bootTestMAC, 0, bootMenuAccess{}),
		"image": env.script(bootTestMAC, 0, bootMenuAccess{imageID: image.ID}),
	} {
		found := false
		for _, line := range strings.Split(script, "\n") {
			if strings.HasPrefix(line, "sanboot ") && strings.Contains(line, "/isos/image.iso") {
				found = strings.HasSuffix(line, " || goto failed")
			}
		}
		if !found || !strings.Contains(script, "\n:failed\n") {
			test.Errorf("%s: a failed boot ends the script:\n%s", name, script)
		}
	}
}

func TestEscapeLeavesSubmenu(test *testing.T) {
	for _, arranged := range []bool{false, true} {
		env := newLayoutEnv(test)
		outer := env.group("Outer", nil)
		inner := env.group("Inner", outer)
		env.image("image", inner, nil)
		if arranged {
			env.root(menulayout.GroupKey(outer.ID), "local")
		}
		script := env.script(bootTestMAC, 0, bootMenuAccess{})
		for menu, above := range map[string]string{
			"start":                          "start",
			fmt.Sprintf("group%d", outer.ID): "start",
			fmt.Sprintf("group%d", inner.ID): fmt.Sprintf("group%d", outer.ID),
		} {
			if !strings.Contains(scriptSection(script, menu), " selected || goto "+above+"\n") {
				test.Errorf("arranged %t: Escape in %s does not lead to %s:\n%s", arranged, menu, above, scriptSection(script, menu))
			}
		}
	}
}

func TestMenuPreviewSecretsFollowRole(test *testing.T) {
	env := newEmulatorEnv(test, false, storagetest.New(test))
	target := &models.SANTarget{Name: "lun0", URI: "iscsi:192.0.2.9::::disk0", CHAPUsername: "initiator", CHAPPassword: "forward-secret", ReverseCHAPUsername: "target", ReverseCHAPPassword: "reverse-secret"}
	if err := env.store.CreateSANTarget(target); err != nil {
		test.Fatal(err)
	}
	const mac = "02:00:00:00:00:0c"
	if err := env.store.CreateClient(&models.Client{MACAddress: mac, Enabled: true, ShowPublicImages: true, SANTargetID: &target.ID}); err != nil {
		test.Fatal(err)
	}
	base := "https://192.0.2.10:8443/api/clients/menu-preview"
	menu := url.Values{"url": {env.server.bootEndpoint("/menu.ipxe") + "?mac=" + mac}}
	unlocked := url.Values{"url": {env.authURL()}, "action": {"menu"}, "mac": {mac}}
	for name, address := range map[string]string{
		"preview":        base + "?mac=" + mac,
		"emulated menu":  base + "/request?" + menu.Encode(),
		"emulated login": base + "/request?" + unlocked.Encode(),
	} {
		for role, token := range map[string]string{"viewer": env.viewer, "admin": env.admin} {
			status, _, body := env.call(http.MethodGet, address, token, "")
			if status != http.StatusOK || !strings.Contains(body, "set username initiator") {
				test.Fatalf("%s as %s: %d %s", name, role, status, body)
			}
			for _, secret := range []string{"forward-secret", "reverse-secret"} {
				if strings.Contains(body, secret) != (role == "admin") {
					test.Errorf("%s as %s: password shown is %t", name, role, role != "admin")
				}
			}
		}
	}
	if script := env.server.renderBootMenuWithAccess(mac, "", false, bootMenuAccess{}).Script; !strings.Contains(script, "set password forward-secret\n") {
		test.Error("clients must receive the real credentials")
	}
}
