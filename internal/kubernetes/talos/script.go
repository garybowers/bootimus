package talos

import (
	"errors"
	"fmt"
	"net/url"
	"strings"
	"unicode"
	"unicode/utf8"

	"bootimus/internal/kubernetes"
	"bootimus/internal/models"
)

const (
	archARM64 = "arm64"

	kernelFile    = "vmlinuz"
	initramfsFile = "initramfs.xz"

	fixedArgs     = "init_on_alloc=1 slab_nomerge pti=on console=tty0 console=ttyS0 printk.devkmsg=on talos.platform=metal"
	serialConsole = "console=ttyS0"
	joinArg       = "siderolink.api="
	maxArgsLength = 4096
)

var (
	errUnsafeArgs = errors.New("the boot script holds kernel options that cannot be used safely")

	firmwareArchs   = map[string][]string{kubernetes.ArchAMD64: {"x86_64", "i386"}, archARM64: {"arm64"}}
	clusterOwnsArgs = []string{"siderolink.", "talos.events.sink=", "talos.logging.kernel=", "talos.config=", "initrd="}
)

func validateArgs(args string) error {
	if len(args) > maxArgsLength || !utf8.ValidString(args) || strings.Contains(args, "${") || strings.HasSuffix(args, `\`) {
		return errUnsafeArgs
	}
	if strings.ContainsFunc(args, func(character rune) bool { return !unicode.IsPrint(character) }) {
		return errUnsafeArgs
	}
	for _, word := range strings.Fields(args) {
		if word == "||" || word == "&&" || word == ";" || strings.HasPrefix(word, "#") {
			return errUnsafeArgs
		}
	}
	return nil
}

func joinsByItself(args string) bool {
	for _, word := range strings.Fields(args) {
		if strings.HasPrefix(word, joinArg) && len(word) > len(joinArg) {
			return true
		}
	}
	return false
}

func clusterArgs(factoryArgs string) (string, error) {
	if strings.TrimSpace(factoryArgs) == "" {
		return fixedArgs, nil
	}
	if err := validateArgs(factoryArgs); err != nil {
		return "", err
	}
	var kept []string
	serial := false
	for _, word := range strings.Fields(factoryArgs) {
		if hasAnyPrefix(word, clusterOwnsArgs) {
			continue
		}
		serial = serial || word == serialConsole || strings.HasPrefix(word, serialConsole+",")
		kept = append(kept, word)
	}
	if !serial {
		kept = append(kept, serialConsole)
	}
	return strings.Join(kept, " "), nil
}

func hasAnyPrefix(word string, prefixes []string) bool {
	for _, prefix := range prefixes {
		if strings.HasPrefix(word, prefix) {
			return true
		}
	}
	return false
}

func (Provider) JoinScript(image *models.NodeImage, client *models.Client, ctx kubernetes.BootContext) (string, error) {
	if !image.SelfJoining {
		return "", errors.New("the node image holds no join settings")
	}
	if err := validateArgs(image.KernelArgs); err != nil {
		return "", err
	}
	return bootScript(image, fmt.Sprintf("Booting Talos %s on %s...", image.Version, kubernetes.Arch(image)), image.KernelArgs, ctx), nil
}

func bootScript(image *models.NodeImage, greeting, args string, ctx kubernetes.BootContext) string {
	base := fmt.Sprintf("%s/talos/%s/%s", ctx.AssetBaseURL, url.PathEscape(image.Version), url.PathEscape(image.ImageRef))
	if image.Revision != "" {
		base = ctx.AssetBaseURL + "/" + image.Revision
	}
	arch := kubernetes.Arch(image)

	var sb strings.Builder
	fmt.Fprintf(&sb, "#!ipxe\nimgfree\necho %s\n", greeting)
	for _, firmware := range firmwareArchs[arch] {
		fmt.Fprintf(&sb, "iseq ${buildarch} %s && goto node_image ||\n", firmware)
	}
	fmt.Fprintf(&sb, "echo This node image is for %s processors, but this machine started as ${buildarch}.\n", arch)
	sb.WriteString("echo Choose a node image for this type of processor in Bootimus.\nsleep 30\nexit 1\n:node_image\n")
	fmt.Fprintf(&sb, "kernel %s/%s%s initrd=%s %s || goto node_failed\n", base, kernelFile, ctx.AssetQuery, initramfsFile, args)
	fmt.Fprintf(&sb, "initrd %s/%s%s || goto node_failed\n", base, initramfsFile, ctx.AssetQuery)
	sb.WriteString("boot || goto node_failed\n:node_failed\n")
	if ctx.RetryURL != "" {
		sb.WriteString("isset ${node_retry} && goto node_stop ||\nset node_retry 1\n")
		sb.WriteString("echo The node image did not start. Trying again in 10 seconds...\nsleep 10\n")
		fmt.Fprintf(&sb, "chain --replace %s ||\n", ctx.RetryURL)
	}
	sb.WriteString(":node_stop\necho The node image did not start. Check the Bootimus log.\nsleep 10\nexit 1\n")
	return sb.String()
}
