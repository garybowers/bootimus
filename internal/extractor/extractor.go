package extractor

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path"
	"path/filepath"
	"strings"

	"bootimus/internal/pathsafe"
	"bootimus/internal/udf"
	"bootimus/internal/wim"

	"github.com/kdomanski/iso9660"
)

func safeGetChildren(dir *iso9660.File) ([]*iso9660.File, error) {
	all, err := dir.GetAllChildren()
	if err != nil {
		return nil, err
	}
	filtered := make([]*iso9660.File, 0, len(all))
	for _, f := range all {
		name := f.Name()
		if name != "\x00" && name != "\x01" && name != "." && name != ".." {
			filtered = append(filtered, f)
		}
	}
	return filtered, nil
}

type BootFiles struct {
	Kernel          string
	Initrd          string
	BootParams      string
	BootWim         string
	Distro          string
	ExtractedDir    string
	SquashfsPath    string
	ShimPath        string
	NetbootRequired bool
	NetbootURL      string
	NetbootArch     string
	InstallWim      string
	Loaders         []string
	WIMFiles        []WIMFile
}

var ErrUnsafeEntry = errors.New("image contains an entry with an unsafe name")

type Extractor struct {
	dataDir  string
	progress *ProgressReporter
	ctx      context.Context
}

func New(dataDir string) (*Extractor, error) {
	return &Extractor{
		dataDir: dataDir,
		ctx:     context.Background(),
	}, nil
}

func (e *Extractor) SetProgress(p *ProgressReporter) {
	e.progress = p
}

func (e *Extractor) SetContext(ctx context.Context) {
	e.ctx = ctx
}

func (e *Extractor) reader(r io.Reader) io.Reader {
	return cancellable{e.ctx, r}
}

func (e *Extractor) Extract(isoPath string) (*BootFiles, error) {
	bootFiles, err := e.extract(isoPath)
	if e.ctx.Err() != nil {
		return nil, e.ctx.Err()
	}
	if err != nil {
		return nil, err
	}
	e.detectShim(isoPath, bootFiles)
	return bootFiles, nil
}

func (e *Extractor) extract(isoPath string) (*BootFiles, error) {
	isUDF, err := detectISOFormat(isoPath)
	if err != nil {
		log.Printf("Warning: failed to detect ISO format, will try both methods: %v", err)
	}

	if isUDF {
		log.Printf("Detected UDF format, using UDF reader")
		bootFiles, err := e.extractViaUDF(isoPath)
		if err == nil {
			return bootFiles, nil
		}
		if e.ctx.Err() != nil {
			return nil, e.ctx.Err()
		}
		log.Printf("UDF extraction failed (%v), trying ISO9660 as fallback", err)
		bootFiles, err = e.extractViaISO9660(isoPath)
		if err != nil {
			return nil, fmt.Errorf("both UDF and ISO9660 extraction failed: %w", err)
		}
		return bootFiles, nil
	}

	bootFiles, err := e.extractViaISO9660(isoPath)
	if err == nil {
		return bootFiles, nil
	}
	if e.ctx.Err() != nil {
		return nil, e.ctx.Err()
	}

	log.Printf("ISO9660 extraction failed (%v), trying UDF method", err)

	bootFiles, err = e.extractViaUDF(isoPath)
	if err == nil {
		return bootFiles, nil
	}
	if e.ctx.Err() != nil {
		return nil, e.ctx.Err()
	}

	log.Printf("Both ISO9660 and UDF failed, trying bsdtar fallback extraction")
	bootFiles, bsdtarErr := e.extractViaBsdtar(isoPath)
	if bsdtarErr != nil {
		return nil, fmt.Errorf("all extraction methods failed (ISO9660, UDF, bsdtar): %w", bsdtarErr)
	}
	return bootFiles, nil
}

func (e *Extractor) detectShim(isoPath string, files *BootFiles) {
	if files == nil || isWindowsDistro(files.Distro) {
		return
	}
	bootFilesDir := filepath.Join(e.dataDir, relativeISOBase(e.dataDir, isoPath))
	files.ShimPath = DetectShim(bootFilesDir)
	if files.ShimPath != "" {
		log.Printf("Detected Secure Boot shim in extracted ISO: %s", files.ShimPath)
	}
}

func DetectShim(bootFilesDir string) string {
	for _, name := range []string{"bootx64.efi", "bootaa64.efi"} {
		if rel := resolveExtractedRelPath(bootFilesDir, "EFI/BOOT/"+name); rel != "" {
			return rel
		}
	}
	return ""
}

func relativeISOBase(dataDir, isoPath string) string {
	rel, err := filepath.Rel(dataDir, isoPath)
	if err != nil || strings.HasPrefix(rel, "..") || filepath.IsAbs(rel) {
		rel = filepath.Base(isoPath)
	}
	return strings.TrimSuffix(rel, filepath.Ext(rel))
}

func (e *Extractor) extractViaBsdtar(isoPath string) (*BootFiles, error) {
	filename := filepath.Base(isoPath)
	isoBase := relativeISOBase(e.dataDir, isoPath)
	extractDir := filepath.Join(e.dataDir, isoBase, "iso")

	if err := os.MkdirAll(extractDir, 0755); err != nil {
		return nil, fmt.Errorf("failed to create extraction dir: %w", err)
	}

	log.Printf("bsdtar: Extracting %s to %s", filename, extractDir)
	if err := extractWithBsdtar(e.ctx, isoPath, extractDir, nil); err != nil {
		return nil, err
	}

	bootPaths := []struct{ kernel, initrd, squashfs string }{
		{"casper/vmlinuz", "casper/initrd", "casper/filesystem.squashfs"},
		{"casper/vmlinuz.efi", "casper/initrd.lz", "casper/filesystem.squashfs"},
		{"casper/vmlinuz", "casper/initrd.lz", "casper/filesystem.squashfs"},
		{"casper/vmlinuz", "casper/initrd.gz", "casper/filesystem.squashfs"},
		{"live/vmlinuz", "live/initrd.img", "live/filesystem.squashfs"},
		{"vmlinuz", "initrd.img", "live/filesystem.squashfs"},
		{"boot/vmlinuz-linux", "boot/initramfs-linux.img", ""},
		{"arch/boot/x86_64/vmlinuz-linux", "arch/boot/x86_64/initramfs-linux.img", ""},
		{"images/pxeboot/vmlinuz", "images/pxeboot/initrd.img", ""},
		{"boot/x86_64/loader/linux", "boot/x86_64/loader/initrd", ""},
	}

	baseDir := filepath.Join(e.dataDir, isoBase)
	for _, bp := range bootPaths {
		kPath := filepath.Join(extractDir, bp.kernel)
		iPath := filepath.Join(extractDir, bp.initrd)
		if fileExistsOnDisk(kPath) && fileExistsOnDisk(iPath) {
			kernelDest := filepath.Join(baseDir, "vmlinuz")
			initrdDest := filepath.Join(baseDir, "initrd")

			copyFile := func(src, dst string) error {
				in, err := os.Open(src)
				if err != nil {
					return err
				}
				defer in.Close()
				out, err := os.Create(dst)
				if err != nil {
					return err
				}
				defer out.Close()
				_, err = io.Copy(out, e.reader(in))
				return err
			}

			if err := copyFile(kPath, kernelDest); err != nil {
				return nil, fmt.Errorf("failed to copy kernel: %w", err)
			}
			if err := copyFile(iPath, initrdDest); err != nil {
				return nil, fmt.Errorf("failed to copy initrd: %w", err)
			}

			squashfs := ""
			if bp.squashfs != "" && fileExistsOnDisk(filepath.Join(extractDir, bp.squashfs)) {
				squashfs = "iso/" + bp.squashfs
			}

			distro := detectDistroFromFilename(filename)
			if isTrueNASScale(func(path string) bool {
				return fileExistsOnDisk(filepath.Join(extractDir, filepath.FromSlash(strings.TrimPrefix(path, "/"))))
			}) {
				distro = "truenas-scale"
			}

			log.Printf("bsdtar: Found kernel=%s initrd=%s squashfs=%s distro=%s", bp.kernel, bp.initrd, squashfs, distro)
			return &BootFiles{
				Kernel:       kernelDest,
				Initrd:       initrdDest,
				Distro:       distro,
				SquashfsPath: squashfs,
			}, nil
		}
	}

	return nil, fmt.Errorf("bsdtar extracted files but no kernel/initrd found")
}

func detectDistroFromFilename(filename string) string {
	lower := strings.ToLower(filename)
	patterns := map[string]string{
		"ubuntu": "ubuntu", "debian": "debian", "mint": "mint", "popos": "popos",
		"pop-os": "popos", "elementary": "elementary", "zorin": "zorin",
		"arch": "arch", "cachyos": "arch", "endeavouros": "arch", "manjaro": "manjaro",
		"fedora": "fedora", "centos": "centos", "rocky": "fedora", "alma": "fedora",
		"nixos": "nixos", "opensuse": "opensuse", "alpine": "alpine", "gentoo": "gentoo",
		"void": "void", "slackware": "slackware", "freebsd": "freebsd",
		"openbsd": "openbsd", "netbsd": "netbsd",
		"proxmox": "proxmox", "truenas-scale": "truenas-scale", "kali": "kali", "parrot": "parrot",
	}
	for pattern, distro := range patterns {
		if strings.Contains(lower, pattern) {
			return distro
		}
	}
	return ""
}

func detectISOFormat(isoPath string) (bool, error) {
	f, err := os.Open(isoPath)
	if err != nil {
		return false, fmt.Errorf("failed to open ISO: %w", err)
	}
	defer f.Close()

	var hasUDF, hasISO9660 bool

	anchorOffset := int64(256 * 2048)
	anchorBuf := make([]byte, 16)
	_, err = f.ReadAt(anchorBuf, anchorOffset)
	if err == nil {
		tagIdentifier := uint16(anchorBuf[0]) | uint16(anchorBuf[1])<<8
		if tagIdentifier == 0x0002 {
			hasUDF = true
		}
	}

	pvdOffset := int64(16 * 2048)
	pvdBuf := make([]byte, 6)
	_, err = f.ReadAt(pvdBuf, pvdOffset)
	if err == nil {
		if pvdBuf[0] == 0x01 && string(pvdBuf[1:6]) == "CD001" {
			hasISO9660 = true
		}
	}

	if hasUDF && hasISO9660 {
		log.Printf("Detected hybrid ISO (both UDF and ISO9660), preferring UDF")
		return true, nil
	} else if hasUDF {
		log.Printf("Detected UDF format (anchor descriptor found at sector 256)")
		return true, nil
	} else if hasISO9660 {
		log.Printf("Detected ISO9660 format (primary volume descriptor found at sector 16)")
		return false, nil
	}

	log.Printf("Could not definitively detect format, defaulting to ISO9660")
	return false, nil
}

func (e *Extractor) extractViaISO9660(isoPath string) (*BootFiles, error) {
	f, err := os.Open(isoPath)
	if err != nil {
		return nil, fmt.Errorf("failed to open ISO: %w", err)
	}
	defer f.Close()

	img, err := iso9660.OpenImage(f)
	if err != nil {
		return nil, fmt.Errorf("failed to read ISO image: %w", err)
	}

	reader := &ISO9660Reader{img: img, isoPath: isoPath, extract: e}
	bootFiles, err := e.detectAndExtractUnified(reader, isoPath)
	if err != nil {
		return nil, err
	}

	return bootFiles, nil
}

func (e *Extractor) detectAndExtract(img *iso9660.Image, isoPath string) (*BootFiles, error) {
	distroName := detectDistroName(img, isoPath)

	detectors := []struct {
		name     string
		detector func(*iso9660.Image) (*BootFiles, error)
	}{
		{"Windows", e.detectWindows},
		{"Ubuntu/Debian Family", e.detectUbuntuDebian},
		{"Arch Linux Family", e.detectArch},
		{"Fedora/RHEL Family", e.detectFedoraRHEL},
		{"CentOS/Rocky/Alma Family", e.detectCentOS},
		{"FreeBSD", e.detectFreeBSD},
		{"OpenSUSE", e.detectOpenSUSE},
		{"NixOS", e.detectNixOS},
	}

	var errors []string
	for _, d := range detectors {
		if files, err := d.detector(img); err == nil && files != nil {
			if distroName != "" && !isWindowsDistro(files.Distro) {
				files.Distro = distroName
			}
			if err := e.cacheBootFiles(files, img, isoPath); err != nil {
				return nil, err
			}
			return files, nil
		} else {
			errors = append(errors, fmt.Sprintf("%s: %v", d.name, err))
		}
	}

	return nil, fmt.Errorf("unsupported distribution or unable to find boot files (tried: %s)", strings.Join(errors, "; "))
}

func readFileContent(img *iso9660.Image, path string) string {
	file, err := findFile(img, path)
	if err != nil {
		return ""
	}

	if file.IsDir() {
		return ""
	}

	reader := file.Reader()
	content, err := io.ReadAll(reader)
	if err != nil {
		return ""
	}

	return string(content)
}

func detectDistroName(img *iso9660.Image, isoPath string) string {
	filename := strings.ToLower(filepath.Base(isoPath))

	distroPatterns := map[string]string{
		"windows":         "windows",
		"win10":           "windows",
		"win11":           "windows",
		"win7":            "windows",
		"win8":            "windows",
		"server2022":      "windows",
		"server2019":      "windows",
		"server2016":      "windows",
		"popos":           "popos",
		"pop-os":          "popos",
		"pop_os":          "popos",
		"manjaro":         "manjaro",
		"mint":            "mint",
		"linuxmint":       "mint",
		"elementary":      "elementary",
		"zorin":           "zorin",
		"ubuntu":          "ubuntu",
		"debian":          "debian",
		"arch":            "arch",
		"fedora":          "fedora",
		"centos":          "centos",
		"rocky":           "rocky",
		"alma":            "alma",
		"kali":            "kali",
		"parrot":          "parrot",
		"tails":           "tails",
		"opensuse":        "opensuse",
		"freebsd":         "freebsd",
		"openbsd":         "openbsd",
		"netbsd":          "netbsd",
		"nixos":           "nixos",
		"endeavouros":     "endeavouros",
		"garuda":          "garuda",
		"arco":            "arco",
		"cachyos":         "arch",
		"cachy":           "arch",
		"artix":           "arch",
		"blackarch":       "arch",
		"parabola":        "arch",
		"devuan":          "debian",
		"antix":           "debian",
		"mx-":             "debian",
		"mxlinux":         "debian",
		"pureos":          "debian",
		"deepin":          "debian",
		"lmde":            "debian",
		"sparky":          "debian",
		"bunsenlabs":      "debian",
		"xubuntu":         "ubuntu",
		"kubuntu":         "ubuntu",
		"lubuntu":         "ubuntu",
		"edubuntu":        "ubuntu",
		"budgie":          "ubuntu",
		"ubuntumate":      "ubuntu",
		"ubuntustudio":    "ubuntu",
		"noble":           "ubuntu",
		"jammy":           "ubuntu",
		"mageia":          "fedora",
		"nobara":          "fedora",
		"ultramarine":     "fedora",
		"eurolinux":       "centos",
		"springdale":      "centos",
		"oracle":          "centos",
		"oraclelinux":     "centos",
		"scientificlinux": "centos",
		"gentoo":          "gentoo",
		"calculate":       "gentoo",
		"void":            "void",
		"slackware":       "slackware",
		"solus":           "solus",
		"steamos":         "arch",
		"tinycore":        "tinycore",
		"alpine":          "alpine",
		"clearlinux":      "clearlinux",
		"clear-linux":     "clearlinux",
	}

	for pattern, distro := range distroPatterns {
		if strings.Contains(filename, pattern) {
			return distro
		}
	}

	if fileExists(img, "/.disk/info") {
		if content := readFileContent(img, "/.disk/info"); content != "" {
			contentLower := strings.ToLower(content)
			for pattern, distro := range distroPatterns {
				if strings.Contains(contentLower, pattern) {
					return distro
				}
			}
		}
	}

	return ""
}

func (e *Extractor) detectUbuntuDebian(img *iso9660.Image) (*BootFiles, error) {
	log.Printf("Checking for Ubuntu/Debian ISO...")

	log.Printf("Checking /casper with wildcard matching...")
	if found := findKernelInitrd(img, "/casper", "vmlinuz", "initrd"); found != nil {
		log.Printf("Found kernel/initrd in /casper using wildcard matching")
		found.Distro = "ubuntu"
		found.BootParams = ""
		return found, nil
	}

	if found := findCasperVariant(img); found != nil {
		found.Distro = "ubuntu"
		found.BootParams = ""
		return found, nil
	}

	if found := findInstallVariant(img); found != nil {
		found.Distro = "debian"
		found.BootParams = ""
		found.NetbootRequired = true
		found.NetbootURL = "https://deb.debian.org/debian/dists/trixie/main/installer-amd64/current/images/netboot/netboot.tar.gz"
		return found, nil
	}

	paths := []struct {
		kernel     string
		initrd     string
		distro     string
		bootParams string
	}{
		{"/casper/vmlinuz", "/casper/initrd", "ubuntu", ""},
		{"/casper/vmlinuz", "/casper/initrd.lz", "ubuntu", ""},
		{"/casper/vmlinuz", "/casper/initrd.gz", "ubuntu", ""},
		{"/casper/vmlinuz.efi", "/casper/initrd.lz", "ubuntu", ""},
		{"/casper/vmlinuz.efi", "/casper/initrd", "ubuntu", ""},
		{"/casper/vmlinuz.efi", "/casper/initrd.gz", "ubuntu", ""},
		{"/install/vmlinuz", "/install/initrd.gz", "ubuntu-installer", ""},
		{"/install.amd/vmlinuz", "/install.amd/initrd.gz", "ubuntu-installer", ""},
		{"/install/vmlinuz", "/install/initrd.gz", "debian", ""},
		{"/install.amd/vmlinuz", "/install.amd/initrd.gz", "debian", ""},
		{"/install.a64/vmlinuz", "/install.a64/initrd.gz", "debian", ""},
		{"/live/vmlinuz", "/live/initrd.img", "debian", ""},
		{"/live/vmlinuz1", "/live/initrd1.img", "debian", ""},
		{"/live/vmlinuz-*", "/live/initrd.img-*", "debian", ""},
		{"/vmlinuz", "/initrd.img", "debian", ""},
		{"/boot/linux26", "/boot/initrd.img", "debian", ""},
	}

	for _, p := range paths {
		if strings.Contains(p.kernel, "*") {
			if found := findKernelInitrd(img, "/live", "vmlinuz", "initrd.img"); found != nil {
				found.Distro = "debian"
				found.BootParams = ""
				return found, nil
			}
		} else if fileExists(img, p.kernel) && fileExists(img, p.initrd) {
			bootFiles := &BootFiles{
				Kernel:     p.kernel,
				Initrd:     p.initrd,
				Distro:     p.distro,
				BootParams: p.bootParams,
			}
			if p.distro == "debian" && strings.Contains(p.kernel, "/install") {
				bootFiles.NetbootRequired = true
				if strings.Contains(p.kernel, "/install.a64") {
					bootFiles.NetbootURL = "https://deb.debian.org/debian/dists/trixie/main/installer-arm64/current/images/netboot/netboot.tar.gz"
				} else {
					bootFiles.NetbootURL = "https://deb.debian.org/debian/dists/trixie/main/installer-amd64/current/images/netboot/netboot.tar.gz"
				}
			}
			if p.distro == "ubuntu-installer" && (strings.Contains(p.kernel, "/install") || strings.Contains(p.kernel, "/install.amd")) {
				bootFiles.Distro = "ubuntu"
				bootFiles.NetbootRequired = true
				bootFiles.NetbootURL = "https://archive.ubuntu.com/ubuntu/dists/noble/main/installer-amd64/current/legacy-images/netboot/netboot.tar.gz"
			}
			return bootFiles, nil
		}
	}

	return nil, fmt.Errorf("kernel/initrd not found in common Ubuntu/Debian paths")
}

func findCasperVariant(img *iso9660.Image) *BootFiles {
	rootDir, err := findFile(img, "/")
	if err != nil {
		return nil
	}

	children, err := safeGetChildren(rootDir)
	if err != nil {
		return nil
	}

	for _, child := range children {
		name := child.Name()
		if !strings.HasPrefix(strings.ToLower(name), "casper") {
			continue
		}

		dirPath := "/" + name
		if found := findKernelInitrd(img, dirPath, "vmlinuz", "initrd"); found != nil {
			return found
		}
	}

	return nil
}

func findInstallVariant(img *iso9660.Image) *BootFiles {
	rootDir, err := findFile(img, "/")
	if err != nil {
		return nil
	}

	children, err := safeGetChildren(rootDir)
	if err != nil {
		return nil
	}

	for _, child := range children {
		name := child.Name()
		nameLower := strings.ToLower(name)
		if !strings.HasPrefix(nameLower, "install") {
			continue
		}

		dirPath := "/" + name
		if found := findKernelInitrd(img, dirPath, "vmlinuz", "initrd"); found != nil {
			return found
		}
	}

	return nil
}

func findKernelInitrd(img *iso9660.Image, dir, kernelPrefix, initrdPrefix string) *BootFiles {
	dirFile, err := findFile(img, dir)
	if err != nil || !dirFile.IsDir() {
		log.Printf("Directory %s not found or not a directory", dir)
		return nil
	}

	children, err := safeGetChildren(dirFile)
	if err != nil {
		log.Printf("Failed to get children of %s: %v", dir, err)
		return nil
	}

	log.Printf("Searching in %s for kernel pattern '%s' and initrd pattern '%s'", dir, kernelPrefix, initrdPrefix)
	var kernel, initrd, squashfs string
	var fileNames []string
	for _, child := range children {
		name := child.Name()
		fileNames = append(fileNames, name)
		nameLower := strings.ToLower(name)
		kernelLower := strings.ToLower(kernelPrefix)
		initrdLower := strings.ToLower(initrdPrefix)

		if kernel == "" && (strings.HasPrefix(nameLower, kernelLower) || strings.Contains(nameLower, kernelLower)) {
			kernel = filepath.Join(dir, name)
			log.Printf("Found kernel: %s", kernel)
		}
		if initrd == "" && (strings.HasPrefix(nameLower, initrdLower) || strings.Contains(nameLower, initrdLower)) {
			initrd = filepath.Join(dir, name)
			log.Printf("Found initrd: %s", initrd)
		}
		if squashfs == "" && strings.Contains(nameLower, "filesystem.squashfs") {
			squashfs = filepath.Join(dir, name)
			log.Printf("Found squashfs: %s", squashfs)
		}
	}

	if kernel != "" && initrd != "" {
		return &BootFiles{
			Kernel:       kernel,
			Initrd:       initrd,
			SquashfsPath: squashfs,
		}
	}

	log.Printf("No matching kernel/initrd found in %s", dir)
	return nil
}

func (e *Extractor) detectFedoraRHEL(img *iso9660.Image) (*BootFiles, error) {
	kernel := "/images/pxeboot/vmlinuz"
	initrd := "/images/pxeboot/initrd.img"

	if fileExists(img, kernel) && fileExists(img, initrd) {
		return &BootFiles{
			Kernel:     kernel,
			Initrd:     initrd,
			Distro:     "fedora",
			BootParams: "",
		}, nil
	}

	return nil, fmt.Errorf("not Fedora/RHEL")
}

func (e *Extractor) detectCentOS(img *iso9660.Image) (*BootFiles, error) {
	kernel := "/images/pxeboot/vmlinuz"
	initrd := "/images/pxeboot/initrd.img"

	if fileExists(img, kernel) && fileExists(img, initrd) {
		return &BootFiles{
			Kernel:     kernel,
			Initrd:     initrd,
			Distro:     "centos",
			BootParams: "",
		}, nil
	}

	return nil, fmt.Errorf("not CentOS/Rocky/Alma")
}

func (e *Extractor) detectArch(img *iso9660.Image) (*BootFiles, error) {
	kernel := "/arch/boot/x86_64/vmlinuz-linux"
	initrd := "/arch/boot/x86_64/initramfs-linux.img"

	if fileExists(img, kernel) && fileExists(img, initrd) {
		return &BootFiles{
			Kernel:     kernel,
			Initrd:     initrd,
			Distro:     "arch",
			BootParams: "",
		}, nil
	}

	return nil, fmt.Errorf("not Arch Linux")
}

func (e *Extractor) detectFreeBSD(img *iso9660.Image) (*BootFiles, error) {
	paths := []struct {
		kernel     string
		initrd     string
		bootParams string
	}{
		{"/boot/kernel/kernel", "/boot/mfsroot.gz", ""},
		{"/boot/kernel/kernel", "/boot/kernel/kernel", ""},
	}

	for _, p := range paths {
		if fileExists(img, p.kernel) {
			initrd := p.initrd
			if !fileExists(img, initrd) {
				initrd = p.kernel
			}
			return &BootFiles{
				Kernel:     p.kernel,
				Initrd:     initrd,
				Distro:     "freebsd",
				BootParams: "",
			}, nil
		}
	}

	return nil, fmt.Errorf("not FreeBSD")
}

func (e *Extractor) detectOpenSUSE(img *iso9660.Image) (*BootFiles, error) {
	kernel := "/boot/x86_64/loader/linux"
	initrd := "/boot/x86_64/loader/initrd"

	if fileExists(img, kernel) && fileExists(img, initrd) {
		return &BootFiles{
			Kernel:     kernel,
			Initrd:     initrd,
			Distro:     "opensuse",
			BootParams: "",
		}, nil
	}

	return nil, fmt.Errorf("not OpenSUSE")
}

func (e *Extractor) detectNixOS(img *iso9660.Image) (*BootFiles, error) {
	storeDir, err := findFile(img, "/boot/nix/store")
	if err != nil {
		return nil, fmt.Errorf("not NixOS: /boot/nix/store not found")
	}

	children, err := safeGetChildren(storeDir)
	if err != nil {
		return nil, fmt.Errorf("not NixOS: failed to read /boot/nix/store")
	}

	var kernel, initrd string

	for _, child := range children {
		if !child.IsDir() {
			continue
		}

		name := child.Name()
		childPath := "/boot/nix/store/" + name

		if strings.Contains(strings.ToLower(name), "linux-") && kernel == "" {
			bzImagePath := childPath + "/bzImage"
			if fileExists(img, bzImagePath) {
				kernel = bzImagePath
				log.Printf("Found NixOS kernel: %s", kernel)
			}
		}

		if strings.Contains(strings.ToLower(name), "initrd-linux-") && initrd == "" {
			initrdPath := childPath + "/initrd"
			if fileExists(img, initrdPath) {
				initrd = initrdPath
				log.Printf("Found NixOS initrd: %s", initrd)
			}
		}

		if kernel != "" && initrd != "" {
			return &BootFiles{
				Kernel:     kernel,
				Initrd:     initrd,
				Distro:     "nixos",
				BootParams: "init=/nix/store/*/init ",
			}, nil
		}
	}

	return nil, fmt.Errorf("not NixOS: kernel or initrd not found in /boot/nix/store")
}

func (e *Extractor) detectWindows(img *iso9660.Image) (*BootFiles, error) {
	return e.detectWindowsUnified(&ISO9660Reader{img: img, extract: e})
}

func (e *Extractor) cacheBootFiles(files *BootFiles, img *iso9660.Image, isoPath string) error {
	isoBase := relativeISOBase(e.dataDir, isoPath)
	bootFilesDir := filepath.Join(e.dataDir, isoBase)

	if err := os.MkdirAll(bootFilesDir, 0755); err != nil {
		return fmt.Errorf("failed to create boot files subdirectory: %w", err)
	}

	if isWindowsDistro(files.Distro) {
		return e.cacheWindowsFiles(files, &ISO9660Reader{img: img, isoPath: isoPath, extract: e}, bootFilesDir)
	}

	kernelDest := filepath.Join(bootFilesDir, "vmlinuz")
	if err := e.extractNamedFile(img, files.Kernel, kernelDest); err != nil {
		return fmt.Errorf("failed to extract kernel: %w", err)
	}
	files.Kernel = kernelDest

	initrdDest := filepath.Join(bootFilesDir, "initrd")
	if err := e.extractNamedFile(img, files.Initrd, initrdDest); err != nil {
		return fmt.Errorf("failed to extract initrd: %w", err)
	}
	files.Initrd = initrdDest

	extractedDir := filepath.Join(bootFilesDir, "iso")
	if err := os.MkdirAll(extractedDir, 0755); err != nil {
		return fmt.Errorf("failed to create extracted ISO directory: %w", err)
	}

	log.Printf("Extracting full ISO contents to %s", extractedDir)
	if err := e.extractISOContents(img, isoPath, extractedDir); err != nil {
		return fmt.Errorf("failed to extract full ISO contents: %w", err)
	}

	files.ExtractedDir = extractedDir

	return nil
}

const maxFolderDepth = 64

func (e *Extractor) extractISOContents(img *iso9660.Image, isoPath, destDir string) error {
	tarErr := extractWithBsdtar(e.ctx, isoPath, destDir, e.progress)
	if tarErr == nil {
		return nil
	}
	if e.ctx.Err() != nil {
		return e.ctx.Err()
	}
	log.Printf("bsdtar extraction unavailable or failed (%v), using the built-in ISO9660 reader; long file names may be shortened", tarErr)

	root, err := img.RootDir()
	if err != nil {
		return fmt.Errorf("failed to get root directory: %w", err)
	}

	dest, err := os.OpenRoot(destDir)
	if err != nil {
		return fmt.Errorf("failed to open extraction directory: %w", err)
	}
	defer dest.Close()

	return e.extractDirectory(root, dest, ".", "/", 0)
}

func (e *Extractor) extractDirectory(dir *iso9660.File, dest *os.Root, destRel, isoPath string, depth int) error {
	if err := e.ctx.Err(); err != nil {
		return err
	}
	if depth > maxFolderDepth {
		return fmt.Errorf("%w: folders are nested too deeply", ErrUnsafeEntry)
	}
	children, err := safeGetChildren(dir)
	if err != nil {
		log.Printf("Warning: failed to get children of %s: %v (skipping)", isoPath, err)
		return nil
	}

	for i := 0; i < len(children); i++ {
		child := children[i]
		name := child.Name()
		if name == "" || name == "." || name == ".." {
			continue
		}

		safeName := sanitiseFilename(name)
		if !pathsafe.EntryName(safeName) {
			return fmt.Errorf("%w: %q in %s", ErrUnsafeEntry, name, isoPath)
		}
		if safeName != name {
			log.Printf("Warning: sanitised filename from '%s' to '%s'", name, safeName)
		}

		childISOPath := path.Join(isoPath, name)
		childRel := filepath.Join(destRel, safeName)

		if child.IsDir() {
			if err := dest.MkdirAll(childRel, 0755); err != nil {
				log.Printf("Warning: failed to create directory %s: %v (skipping)", childISOPath, err)
				continue
			}

			if err := e.extractDirectory(child, dest, childRel, childISOPath, depth+1); err != nil {
				return err
			}
		} else {
			extents := []*iso9660.File{child}
			for i+1 < len(children) && !children[i+1].IsDir() && children[i+1].Name() == name {
				i++
				extents = append(extents, children[i])
			}
			if len(extents) > 1 {
				log.Printf("Extracting multi-extent file %s (%d extents)", childISOPath, len(extents))
			}
			if err := e.extractFile(extents, dest, childRel); err != nil {
				if e.ctx.Err() != nil {
					return e.ctx.Err()
				}
				log.Printf("Warning: failed to extract file %s: %v (skipping)", childISOPath, err)
				continue
			}
		}
	}

	return nil
}

func (e *Extractor) extractFile(extents []*iso9660.File, dest *os.Root, destRel string) error {
	outFile, err := dest.Create(destRel)
	if err != nil {
		return fmt.Errorf("failed to create file: %w", err)
	}
	defer outFile.Close()

	for _, extent := range extents {
		n, err := io.Copy(outFile, e.reader(extent.Reader()))
		if err != nil {
			dest.Remove(destRel)
			return fmt.Errorf("failed to copy file contents: %w", err)
		}
		e.progress.AddBytes(n)
	}

	return nil
}

func sanitiseFilename(name string) string {
	invalid := []string{"\x00", "<", ">", ":", "\"", "|", "?", "*"}
	result := name
	for _, char := range invalid {
		result = strings.ReplaceAll(result, char, "_")
	}

	var cleaned strings.Builder
	for _, r := range result {
		if r >= 32 || r == '\t' || r == '\n' {
			cleaned.WriteRune(r)
		}
	}

	return cleaned.String()
}

func (e *Extractor) GetCachedBootFiles(isoFilename string) (*BootFiles, error) {
	isoBase := strings.TrimSuffix(isoFilename, filepath.Ext(isoFilename))
	bootFilesDir := filepath.Join(e.dataDir, isoBase)

	kernelPath := filepath.Join(bootFilesDir, "vmlinuz")
	initrdPath := filepath.Join(bootFilesDir, "initrd")
	extractedDir := filepath.Join(bootFilesDir, "iso")

	if !fileExistsOnDisk(kernelPath) || !fileExistsOnDisk(initrdPath) {
		return nil, fmt.Errorf("cached files not found")
	}

	metadataPath := filepath.Join(bootFilesDir, "metadata.txt")
	distro := "unknown"
	bootParams := ""
	shimPath := ""

	if data, err := os.ReadFile(metadataPath); err == nil {
		lines := strings.Split(string(data), "\n")
		for _, line := range lines {
			if strings.HasPrefix(line, "distro=") {
				distro = strings.TrimPrefix(line, "distro=")
			}
			if strings.HasPrefix(line, "boot_params=") {
				bootParams = strings.TrimPrefix(line, "boot_params=")
			}
			if strings.HasPrefix(line, "shim_path=") {
				shimPath = strings.TrimPrefix(line, "shim_path=")
			}
		}
	}

	return &BootFiles{
		Kernel:       kernelPath,
		Initrd:       initrdPath,
		Distro:       distro,
		BootParams:   bootParams,
		ShimPath:     shimPath,
		ExtractedDir: extractedDir,
	}, nil
}

func (e *Extractor) SaveMetadata(isoFilename string, files *BootFiles) error {
	isoBase := strings.TrimSuffix(isoFilename, filepath.Ext(isoFilename))
	bootFilesDir := filepath.Join(e.dataDir, isoBase)
	metadataPath := filepath.Join(bootFilesDir, "metadata.txt")

	metadata := fmt.Sprintf("distro=%s\nboot_params=%s\nshim_path=%s\n", files.Distro, files.BootParams, files.ShimPath)
	return os.WriteFile(metadataPath, []byte(metadata), 0644)
}

func fileExists(img *iso9660.Image, path string) bool {
	_, err := findFile(img, path)
	if err == nil {
		return true
	}
	dir := filepath.Dir(path)
	base := strings.ToLower(filepath.Base(path))
	parentFile, err := findFile(img, dir)
	if err != nil || !parentFile.IsDir() {
		return false
	}
	children, err := safeGetChildren(parentFile)
	if err != nil {
		return false
	}
	for _, child := range children {
		if strings.ToLower(child.Name()) == base {
			return true
		}
	}
	return false
}

func fileExistsOnDisk(path string) bool {
	info, err := os.Stat(path)
	if os.IsNotExist(err) {
		return false
	}
	return !info.IsDir()
}

func findFile(img *iso9660.Image, path string) (*iso9660.File, error) {
	path = strings.TrimPrefix(path, "/")
	parts := strings.Split(path, "/")

	root, err := img.RootDir()
	if err != nil {
		return nil, err
	}

	current := root
	for i, part := range parts {
		if part == "" {
			continue
		}

		children, err := safeGetChildren(current)
		if err != nil {
			return nil, fmt.Errorf("failed to get children: %w", err)
		}

		found := false
		for _, child := range children {
			if strings.EqualFold(child.Name(), part) {
				current = child
				found = true
				break
			}
		}

		if !found {
			partUpper := strings.ToUpper(part)
			for _, child := range children {
				childName := child.Name()
				cleanName := strings.Split(childName, ";")[0]
				if strings.EqualFold(cleanName, part) {
					current = child
					found = true
					break
				}
				normalisedChild := strings.ToUpper(strings.ReplaceAll(cleanName, ".", "_"))
				normalisedPart := strings.ToUpper(strings.ReplaceAll(part, ".", "_"))
				if normalisedChild == normalisedPart {
					current = child
					found = true
					break
				}
				if len(partUpper) > 8 && strings.HasPrefix(partUpper, strings.ToUpper(cleanName)) {
					current = child
					found = true
					break
				}
			}
		}

		if !found {
			return nil, fmt.Errorf("path not found: %s (missing: %s)", path, part)
		}

		if i == len(parts)-1 {
			return current, nil
		}

		if !current.IsDir() {
			return nil, fmt.Errorf("not a directory: %s", part)
		}
	}

	return current, nil
}

func (e *Extractor) extractNamedFile(img *iso9660.Image, isoPath, destPath string) error {
	file, err := findFile(img, isoPath)
	if err != nil {
		return fmt.Errorf("file not found in ISO: %s: %w", isoPath, err)
	}

	if file.IsDir() {
		return fmt.Errorf("path is a directory, not a file: %s", isoPath)
	}

	reader := file.Reader()

	dest, err := os.Create(destPath)
	if err != nil {
		return fmt.Errorf("failed to create destination file: %w", err)
	}
	defer dest.Close()

	n, err := io.Copy(dest, e.reader(reader))
	if err != nil {
		return err
	}
	e.progress.AddBytes(n)
	return nil
}

func (e *Extractor) extractViaUDF(isoPath string) (*BootFiles, error) {
	log.Printf("Attempting UDF extraction for %s", isoPath)

	f, err := os.Open(isoPath)
	if err != nil {
		return nil, fmt.Errorf("failed to open ISO: %w", err)
	}
	defer f.Close()

	udfReader := udf.NewReader(f)

	_, err = udfReader.Root()
	if err != nil {
		return nil, fmt.Errorf("failed to read UDF filesystem: %w", err)
	}

	log.Printf("Successfully opened UDF filesystem")

	reader := &UDFReader{reader: udfReader, extract: e}
	bootFiles, err := e.detectAndExtractUnified(reader, isoPath)
	if err != nil {
		return nil, err
	}

	return bootFiles, nil
}

func (e *Extractor) detectAndExtractUnified(reader FileSystemReader, isoPath string) (*BootFiles, error) {
	distroName := detectDistroNameUnified(reader, isoPath)

	detectors := []struct {
		name     string
		detector func(FileSystemReader) (*BootFiles, error)
	}{
		{"Windows", e.detectWindowsUnified},
		{"TrueNAS SCALE", e.detectTrueNASUnified},
		{"Ubuntu/Debian Family", e.detectUbuntuDebianUnified},
		{"Arch Linux Family", e.detectArchUnified},
		{"Fedora/RHEL Family", e.detectFedoraRHELUnified},
		{"CentOS/Rocky/Alma Family", e.detectCentOSUnified},
		{"OpenBSD", e.detectOpenBSDUnified},
		{"NetBSD", e.detectNetBSDUnified},
		{"FreeBSD", e.detectFreeBSDUnified},
		{"OpenSUSE", e.detectOpenSUSEUnified},
		{"NixOS", e.detectNixOSUnified},
		{"Alpine", e.detectAlpineUnified},
		{"Gentoo", e.detectGentooUnified},
		{"Void", e.detectVoidUnified},
		{"Slackware", e.detectSlackwareUnified},
		{"Solus", e.detectSolusUnified},
		{"TinyCore", e.detectTinyCoreUnified},
		{"ClearLinux", e.detectClearLinuxUnified},
		{"Flatcar", e.detectFlatcarUnified},
		{"SystemRescue", e.detectSystemRescueUnified},
	}

	var errors []string
	for _, d := range detectors {
		if files, err := d.detector(reader); err == nil && files != nil {
			if distroName != "" {
				files.Distro = distroName
			}
			resolveNetboot(files)
			if err := e.cacheBootFilesUnified(files, reader, isoPath); err != nil {
				return nil, err
			}
			return files, nil
		} else {
			errors = append(errors, fmt.Sprintf("%s: %v", d.name, err))
		}
	}

	log.Printf("No known distro layout matched, trying generic boot file scanner...")
	if files, err := e.detectGenericUnified(reader); err == nil && files != nil {
		if distroName != "" {
			files.Distro = distroName
		}
		if err := e.cacheBootFilesUnified(files, reader, isoPath); err != nil {
			return nil, err
		}
		log.Printf("Generic scanner succeeded: kernel=%s initrd=%s", files.Kernel, files.Initrd)
		return files, nil
	} else {
		errors = append(errors, fmt.Sprintf("Generic scanner: %v", err))
	}

	return nil, fmt.Errorf("unsupported distribution or unable to find boot files (tried: %s)", strings.Join(errors, "; "))
}

func findFileUDF(reader *udf.Reader, path string) (*udf.File, error) {
	path = strings.TrimPrefix(path, "/")
	if path == "" {
		files, err := reader.Root()
		if err != nil {
			return nil, err
		}
		if len(files) == 0 {
			return nil, fmt.Errorf("empty root directory")
		}
		return files[0], nil
	}

	parts := strings.Split(path, "/")
	files, err := reader.Root()
	if err != nil {
		return nil, err
	}

	for _, part := range parts {
		if part == "" {
			continue
		}

		var found *udf.File
		for _, f := range files {
			if strings.EqualFold(f.Name(), part) {
				found = f
				break
			}
		}

		if found == nil {
			return nil, fmt.Errorf("path not found: %s (missing: %s)", path, part)
		}

		if part == parts[len(parts)-1] {
			return found, nil
		}

		if !found.IsDir() {
			return nil, fmt.Errorf("not a directory: %s", part)
		}

		files, err = found.ReadDir()
		if err != nil {
			return nil, fmt.Errorf("failed to read directory %s: %w", part, err)
		}
	}

	return nil, fmt.Errorf("path not found: %s", path)
}

func fileExistsUDF(reader *udf.Reader, path string) bool {
	_, err := findFileUDF(reader, path)
	return err == nil
}

func (e *Extractor) extractNamedFileUDF(reader *udf.Reader, isoPath, destPath string) error {
	file, err := findFileUDF(reader, isoPath)
	if err != nil {
		return fmt.Errorf("file not found in UDF: %s: %w", isoPath, err)
	}

	if file.IsDir() {
		return fmt.Errorf("path is a directory, not a file: %s", isoPath)
	}

	fileReader, err := file.Open()
	if err != nil {
		return fmt.Errorf("failed to open file: %w", err)
	}

	dest, err := os.Create(destPath)
	if err != nil {
		return fmt.Errorf("failed to create destination file: %w", err)
	}
	defer dest.Close()

	n, err := io.Copy(dest, e.reader(fileReader))
	if err != nil {
		return err
	}
	e.progress.AddBytes(n)
	return nil
}

func (e *Extractor) extractUDFContents(reader *udf.Reader, destDir string) error {
	root, err := reader.Root()
	if err != nil {
		return fmt.Errorf("failed to get root directory: %w", err)
	}

	dest, err := os.OpenRoot(destDir)
	if err != nil {
		return fmt.Errorf("failed to open extraction directory: %w", err)
	}
	defer dest.Close()

	for _, file := range root {
		if err := e.extractUDFFile(file, dest, ".", 0); err != nil {
			if errors.Is(err, ErrUnsafeEntry) || e.ctx.Err() != nil {
				return err
			}
			log.Printf("Warning: failed to extract %s: %v", file.Name(), err)
		}
	}

	return nil
}

func (e *Extractor) extractUDFFile(file *udf.File, dest *os.Root, parentRel string, depth int) error {
	if err := e.ctx.Err(); err != nil {
		return err
	}
	if depth > maxFolderDepth {
		return fmt.Errorf("%w: folders are nested too deeply", ErrUnsafeEntry)
	}
	name := file.Name()
	if !pathsafe.EntryName(name) {
		return fmt.Errorf("%w: %q in %s", ErrUnsafeEntry, name, filepath.ToSlash(parentRel))
	}
	destRel := filepath.Join(parentRel, name)

	if file.IsDir() {
		if err := dest.MkdirAll(destRel, 0755); err != nil {
			return err
		}

		children, err := file.ReadDir()
		if err != nil {
			return err
		}

		for _, child := range children {
			if err := e.extractUDFFile(child, dest, destRel, depth+1); err != nil {
				if errors.Is(err, ErrUnsafeEntry) || e.ctx.Err() != nil {
					return err
				}
				log.Printf("Warning: failed to extract %s: %v", filepath.Join(destRel, child.Name()), err)
			}
		}
	} else {
		fileReader, err := file.Open()
		if err != nil {
			return err
		}

		outFile, err := dest.Create(destRel)
		if err != nil {
			return err
		}
		defer outFile.Close()

		n, err := io.Copy(outFile, e.reader(fileReader))
		if err != nil {
			dest.Remove(destRel)
			return err
		}
		e.progress.AddBytes(n)
	}

	return nil
}

func (e *Extractor) ApplyDriverPacks(bootWimPath string, driverPackPaths []string) error {
	if !wim.IsAvailable() {
		return fmt.Errorf("wimlib-imagex is not installed - driver injection not available")
	}

	wimManager, err := wim.NewManager()
	if err != nil {
		return fmt.Errorf("failed to create WIM manager: %w", err)
	}

	imageCount, err := wimManager.GetImageCount(bootWimPath)
	if err != nil {
		return fmt.Errorf("failed to get WIM image count: %w", err)
	}

	log.Printf("Found %d image(s) in boot.wim", imageCount)

	imageIndex := 2
	if imageCount < 2 {
		imageIndex = 1
	}

	if err := wimManager.InjectDrivers(bootWimPath, driverPackPaths, imageIndex); err != nil {
		return fmt.Errorf("failed to inject drivers: %w", err)
	}

	if err := wimManager.OptimiseWIM(bootWimPath); err != nil {
		log.Printf("Warning: Failed to optimise WIM: %v", err)
	}

	return nil
}
