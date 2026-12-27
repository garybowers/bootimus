package server

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"bootimus/internal/menulayout"
	"bootimus/internal/models"
	"bootimus/internal/storage"
	"bootimus/internal/storage/storagetest"
	"bootimus/internal/tools"
)

func init() {
	viewerReadRoutes["/api/boot-menu/layout"] = true
}

type layoutEnv struct {
	test   *testing.T
	store  storage.Storage
	server *Server
}

func newLayoutEnv(test *testing.T) *layoutEnv {
	test.Helper()
	store := storagetest.New(test)
	env := &layoutEnv{test: test, store: store, server: &Server{config: &Config{Storage: store, DataDir: test.TempDir(), ServerAddr: "192.0.2.10", HTTPPort: 8080}, toolsManager: tools.NewManager(store, test.TempDir())}}
	env.client(bootTestMAC, func(*models.Client) {})
	return env
}

func (env *layoutEnv) must(err error) {
	env.test.Helper()
	if err != nil {
		env.test.Fatal(err)
	}
}

func (env *layoutEnv) client(mac string, change func(*models.Client)) {
	env.test.Helper()
	client := &models.Client{MACAddress: mac, Enabled: true, ShowPublicImages: true}
	change(client)
	env.must(env.store.CreateClient(client))
}

func (env *layoutEnv) group(name string, parent *models.ImageGroup, entries ...string) *models.ImageGroup {
	env.test.Helper()
	group := &models.ImageGroup{Name: name, Enabled: true, MenuEntries: entries}
	if parent != nil {
		group.ParentID = &parent.ID
	}
	env.must(env.store.CreateImageGroup(group))
	return group
}

func (env *layoutEnv) image(name string, group *models.ImageGroup, change func(*models.Image)) *models.Image {
	env.test.Helper()
	image := &models.Image{Name: name, Filename: name + ".iso", Size: 1024, Enabled: true, Public: true, BootMethod: "sanboot"}
	if group != nil {
		image.GroupID = &group.ID
	}
	if change != nil {
		change(image)
	}
	env.must(env.store.CreateImage(image))
	return image
}

func (env *layoutEnv) tool(name string) {
	env.test.Helper()
	env.must(env.store.SaveBootTool(&models.BootTool{Name: name, DisplayName: name, Custom: true, Enabled: true, Downloaded: true, KernelPath: "tool.efi", BootMethod: "chain"}))
}

func (env *layoutEnv) theme(change func(*models.MenuTheme)) {
	env.test.Helper()
	theme, err := env.store.GetMenuTheme()
	env.must(err)
	change(theme)
	env.must(env.store.UpdateMenuTheme(theme))
}

func (env *layoutEnv) root(entries ...string) {
	env.theme(func(theme *models.MenuTheme) { theme.MenuEntries = entries })
}

func (env *layoutEnv) script(mac string, next uint, access bootMenuAccess) string {
	env.test.Helper()
	images, err := env.server.bootImagesForClient(mac)
	env.must(err)
	return env.server.generateIPXEMenuWithAccess(images, mac, next, 0, access)
}

func menuSection(script, label string) string {
	_, rest, found := strings.Cut(script, "\n:"+label+"\n")
	if !found {
		return ""
	}
	section, _, _ := strings.Cut(rest, "\n\n")
	return section
}

func menuTargets(script, label string) string {
	var targets []string
	for _, line := range strings.Split(menuSection(script, label), "\n") {
		if fields := strings.Fields(line); len(fields) > 1 && fields[0] == "item" {
			if fields[1] == "--gap" {
				targets = append(targets, "["+strings.Join(fields[3:], " ")+"]")
			} else {
				targets = append(targets, fields[1])
			}
		}
	}
	return strings.Join(targets, " ")
}

func (env *layoutEnv) wantTargets(script, label, want string) {
	env.test.Helper()
	if got := menuTargets(script, label); got != want {
		env.test.Errorf("%s: got %q, want %q", label, got, want)
	}
}

func TestArrangedMenus(test *testing.T) {
	env := newLayoutEnv(test)
	env.tool("memtest")
	env.tool("shredder")
	rescue := env.group("Rescue && more ${x}", nil, "tool:memtest", "tools", "heading:Leave", "back")
	nested := env.group("Nested", rescue)
	first, second := env.image("first", nil, nil), env.image("second", nil, nil)
	deep := env.image("deep", nested, nil)
	env.root(menulayout.ImageKey(second.Filename), "heading:Picks ${net0/mac} || shell", menulayout.GroupKey(rescue.ID), menulayout.ImageKey(first.Filename), "reboot", "local")
	script := env.script(bootTestMAC, 0, bootMenuAccess{})

	env.wantTargets(script, "start", fmt.Sprintf("iso%d [Picks $ {net0/mac} | shell] group%d iso%d reboot local", second.ID, rescue.ID, first.ID))
	env.wantTargets(script, fmt.Sprintf("group%d", rescue.ID), fmt.Sprintf("tool-memtest tools group%d [Leave] start", nested.ID))
	env.wantTargets(script, fmt.Sprintf("group%d", nested.ID), fmt.Sprintf("[Images:] iso%d [Navigation:] group%d local shell reboot", deep.ID, rescue.ID))
	env.wantTargets(script, "tools", "tool-shredder [] back")
	if !strings.Contains(script, fmt.Sprintf("\n:back\ngoto group%d\n", rescue.ID)) {
		test.Error("the Tools menu must return to the menu that holds it")
	}
	if !strings.Contains(menuSection(script, "start"), "Rescue & more $ {x}") {
		test.Error("names must not be interpreted by iPXE")
	}
	if !strings.Contains(script, fmt.Sprintf(":iso%d\n", deep.ID)) || !strings.Contains(script, fmt.Sprintf("goto group%d\n:iso", nested.ID)) && !strings.HasSuffix(strings.Split(script, ":tools\n")[0], fmt.Sprintf("goto group%d\n", nested.ID)) {
		test.Error("a grouped image must return to its submenu")
	}
}

func TestArrangedMenusFollowClientAccess(test *testing.T) {
	env := newLayoutEnv(test)
	secret := env.group("Secret", nil)
	hidden := env.image("hidden", secret, func(image *models.Image) { image.Public = false })
	env.must(env.store.UpdateImageGroup(secret.ID, &models.ImageGroup{ID: secret.ID, Name: "Secret", Enabled: true, MenuEntries: []string{menulayout.ImageKey(hidden.Filename), "heading:Secret things", "local"}}))
	options := env.group("Power", nil, "reboot")
	env.root(menulayout.GroupKey(secret.ID), menulayout.GroupKey(options.ID), menulayout.ImageKey(hidden.Filename), "local")
	env.client("02:00:00:00:00:09", func(client *models.Client) { client.AllowedImages = models.StringSlice{hidden.Filename} })

	outsider := env.script(bootTestMAC, 0, bootMenuAccess{})
	if strings.Contains(strings.ToLower(outsider), "secret") || strings.Contains(outsider, "hidden") || strings.Contains(outsider, fmt.Sprintf("group%d", secret.ID)) {
		test.Fatalf("a submenu reveals an image the client may not boot:\n%s", outsider)
	}
	env.wantTargets(outsider, "start", fmt.Sprintf("group%d local", options.ID))
	env.wantTargets(outsider, fmt.Sprintf("group%d", options.ID), "start reboot")

	allowed := env.script("02:00:00:00:00:09", 0, bootMenuAccess{})
	env.wantTargets(allowed, "start", fmt.Sprintf("group%d group%d local", secret.ID, options.ID))
	env.wantTargets(allowed, fmt.Sprintf("group%d", secret.ID), fmt.Sprintf("iso%d [Secret things] start local", hidden.ID))
}

func TestArrangedMenusKeepImagePasswordsAndLock(test *testing.T) {
	env := newLayoutEnv(test)
	group := env.group("Protected", nil)
	image := env.image("guarded", group, func(image *models.Image) { image.BootPasswordRequired, image.BootPasswordHash = true, "verifier" })
	env.root(menulayout.GroupKey(group.ID), "local")
	script := env.script(bootTestMAC, 0, bootMenuAccess{global: true, session: "token"})
	env.wantTargets(script, "start", fmt.Sprintf("group%d lock local", group.ID))
	section := strings.Split(strings.SplitN(script, fmt.Sprintf("\n:iso%d\n", image.ID), 2)[1], ":local\n")[0]
	if strings.Contains(section, "/isos/") || strings.Contains(script, "verifier") {
		test.Fatal("an image inside a submenu boots without its password")
	}
}

func TestArrangedMenusDefaultInsideSubmenu(test *testing.T) {
	env := newLayoutEnv(test)
	target := &models.SANTarget{Name: "lun0", URI: "iscsi:192.0.2.9::::disk0"}
	env.must(env.store.CreateSANTarget(target))
	outer := env.group("Outer", nil)
	inner := env.group("Inner", outer, "local", "san")
	image := env.image("image", inner, nil)
	env.root("local", menulayout.GroupKey(outer.ID))
	env.client("02:00:00:00:00:0a", func(client *models.Client) { client.SANTargetID, client.BootFromSAN = &target.ID, true })
	want := func(script, label, selected string) {
		test.Helper()
		if !strings.Contains(menuSection(script, label), "choose --default "+selected+" --timeout") {
			test.Errorf("%s does not preselect %s:\n%s", label, selected, menuSection(script, label))
		}
	}
	outerLabel, innerLabel := fmt.Sprintf("group%d", outer.ID), fmt.Sprintf("group%d", inner.ID)
	for selected, script := range map[string]string{
		fmt.Sprintf("iso%d", image.ID): env.script(bootTestMAC, image.ID, bootMenuAccess{}),
		"san":                          env.script("02:00:00:00:00:0a", 0, bootMenuAccess{}),
	} {
		want(script, "start", outerLabel)
		want(script, outerLabel, innerLabel)
		want(script, innerLabel, selected)
	}

	outer.Enabled = false
	env.must(env.store.UpdateImageGroup(outer.ID, outer))
	script := env.script("02:00:00:00:00:0a", 0, bootMenuAccess{})
	env.wantTargets(script, "start", "san local")
	want(script, "start", "san")

	env.theme(func(theme *models.MenuTheme) { theme.DefaultMenuItem = "reboot" })
	want(env.script(bootTestMAC, 0, bootMenuAccess{}), "start", "local")
}

func TestArrangedMenusHideEmptyAndDisabledSubmenus(test *testing.T) {
	env := newLayoutEnv(test)
	env.tool("memtest")
	empty := env.group("Empty", nil)
	disabled := env.group("Disabled", nil, "tool:memtest")
	disabled.Enabled = false
	env.must(env.store.UpdateImageGroup(disabled.ID, disabled))
	env.root(menulayout.GroupKey(empty.ID), menulayout.GroupKey(disabled.ID), "local")
	script := env.script(bootTestMAC, 0, bootMenuAccess{})
	env.wantTargets(script, "start", "local")
	if menuSection(script, "tools") != "" {
		test.Error("a tool in a disabled submenu must stay hidden")
	}
	env.must(env.store.DeleteImageGroup(disabled.ID))
	script = env.script(bootTestMAC, 0, bootMenuAccess{})
	env.wantTargets(script, "start", "tools local")
	env.wantTargets(script, "tools", "tool-memtest [] back")
}

func TestMenusSurviveSubmenuLoops(test *testing.T) {
	for _, arranged := range []bool{false, true} {
		env := newLayoutEnv(test)
		first := env.group("First", nil)
		second := env.group("Second", first)
		env.image("image", second, nil)
		first.ParentID = &second.ID
		env.must(env.store.UpdateImageGroup(first.ID, first))
		if arranged {
			env.root("local")
		}
		script := env.script(bootTestMAC, 0, bootMenuAccess{})
		if !strings.Contains(menuTargets(script, "start"), fmt.Sprintf("group%d", second.ID)) {
			test.Errorf("arranged %t: the image is out of reach:\n%s", arranged, menuSection(script, "start"))
		}
	}
}

func TestMenuLayoutRouteIsGuardedAndAudited(test *testing.T) {
	env := newEmulatorEnv(test, false, storagetest.New(test))
	body := `{"menus":[{"id":0,"entries":["reboot","local"]}]}`
	if status, _, _ := env.call(http.MethodPut, "/api/boot-menu/layout", env.viewer, body); status != http.StatusForbidden {
		test.Fatalf("viewer update: %d", status)
	}
	if status, _, _ := env.call(http.MethodPut, "/api/boot-menu/layout", "", body); status != http.StatusUnauthorized {
		test.Fatalf("anonymous update: %d", status)
	}
	if status, _, text := env.call(http.MethodPut, "/api/boot-menu/layout", env.admin, body); status != http.StatusOK {
		test.Fatalf("admin update: %d %s", status, text)
	}
	env.server.audit.wait()
	entries, _, err := env.store.ListAuditLogs(storage.AuditLogFilter{Path: "/api/boot-menu/layout", Limit: 10})
	if err != nil {
		test.Fatal(err)
	}
	saved := false
	for _, entry := range entries {
		saved = saved || entry.Username == "operator" && entry.Method == http.MethodPut
	}
	if !saved {
		test.Fatalf("the change is missing from the audit log: %+v", entries)
	}
}
