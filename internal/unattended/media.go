package unattended

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode/utf16"
)

const (
	wimHeaderSize   = 208
	wimXMLOffset    = 72
	maxWIMXML       = 16 << 20
	fallbackWinLang = "en-US"
)

var mediaVersion = regexp.MustCompile(`^[0-9]+(\.[0-9]+)*$`)

type Edition struct {
	Index    int    `json:"index"`
	Name     string `json:"name"`
	ID       string `json:"-"`
	SetupKey string `json:"-"`
}

type Media struct {
	HasInstaller bool
	HasPackages  bool
	Version      string
	Language     string
	Editions     []Edition
}

func ReadMedia(distro, dir string) Media {
	switch AnswerType(distro) {
	case "kickstart":
		_, err := os.Stat(filepath.Join(dir, "images", "install.img"))
		return Media{HasInstaller: err == nil, HasPackages: hasPackages(dir), Version: treeVersion(dir)}
	case "autounattend":
		sources := findChild(dir, "sources")
		media := Media{Language: windowsLanguage(findChild(sources, "lang.ini"))}
		for _, name := range []string{"install.wim", "install.esd", "install.swm"} {
			if editions, err := readEditions(findChild(sources, name)); err == nil {
				media.Editions = addSetupKeys(editions, sources)
				break
			}
		}
		return media
	}
	return Media{}
}

func findChild(dir, name string) string {
	entries, err := os.ReadDir(dir)
	if err == nil {
		for _, entry := range entries {
			if strings.EqualFold(entry.Name(), name) {
				return filepath.Join(dir, entry.Name())
			}
		}
	}
	return filepath.Join(dir, name)
}

func hasPackages(dir string) bool {
	for _, folder := range []string{"", "BaseOS", "minimal", "Everything"} {
		if _, err := os.Stat(filepath.Join(dir, folder, "repodata", "repomd.xml")); err == nil {
			return true
		}
	}
	return false
}

func treeVersion(dir string) string {
	data, err := os.ReadFile(filepath.Join(dir, ".treeinfo"))
	if err == nil {
		for line := range strings.Lines(string(data)) {
			key, value, found := strings.Cut(line, "=")
			if value = strings.TrimSpace(value); found && strings.TrimSpace(key) == "version" && mediaVersion.MatchString(value) {
				return value
			}
		}
	}
	data, err = os.ReadFile(filepath.Join(dir, ".discinfo"))
	if err != nil {
		return ""
	}
	lines := strings.Split(string(data), "\n")
	if len(lines) < 2 {
		return ""
	}
	fields := strings.Fields(lines[1])
	for i := len(fields) - 1; i >= 0; i-- {
		if mediaVersion.MatchString(fields[i]) {
			return fields[i]
		}
	}
	return ""
}

func windowsLanguage(path string) string {
	file, err := os.Open(path)
	if err != nil {
		return fallbackWinLang
	}
	defer file.Close()
	section := ""
	scanner := bufio.NewScanner(io.LimitReader(file, 1<<20))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if strings.HasPrefix(line, "[") {
			section = strings.ToLower(line)
			continue
		}
		name, _, found := strings.Cut(line, "=")
		if found && section == "[available ui languages]" {
			return languageCase(strings.TrimSpace(name))
		}
	}
	return fallbackWinLang
}

func languageCase(tag string) string {
	parts := strings.Split(strings.ToLower(tag), "-")
	if last := len(parts) - 1; last > 0 && len(parts[last]) == 2 {
		parts[last] = strings.ToUpper(parts[last])
	}
	return strings.Join(parts, "-")
}

func readSection(path, section string) map[string]string {
	values := map[string]string{}
	data, err := os.ReadFile(path)
	if err != nil || len(data) > 1<<20 {
		return values
	}
	current := ""
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "[") {
			current = strings.ToLower(line)
			continue
		}
		if current != "["+section+"]" || line == "" {
			continue
		}
		name, value, _ := strings.Cut(line, "=")
		values[strings.ToLower(strings.TrimSpace(name))] = strings.TrimSpace(value)
	}
	return values
}

func addSetupKeys(editions []Edition, sources string) []Edition {
	keys := readSection(findChild(sources, "product.ini"), "cmi")
	prefixes := []string{"", "gvlk"}
	if _, volume := readSection(findChild(sources, "ei.cfg"), "channel")["volume"]; volume {
		prefixes = []string{"gvlk", ""}
	}
	for i := range editions {
		for _, prefix := range prefixes {
			key := keys[prefix+strings.ToLower(editions[i].ID)]
			if editions[i].ID != "" && productKey.MatchString(key) {
				editions[i].SetupKey = key
				break
			}
		}
	}
	return editions
}

func readEditions(path string) ([]Edition, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	header := make([]byte, wimHeaderSize)
	if _, err := io.ReadFull(file, header); err != nil {
		return nil, err
	}
	if !bytes.HasPrefix(header, []byte("MSWIM\x00\x00\x00")) {
		return nil, errors.New("not a Windows image file")
	}
	entry := header[wimXMLOffset : wimXMLOffset+24]
	size := binary.LittleEndian.Uint64(entry[:8]) & (1<<56 - 1)
	offset := binary.LittleEndian.Uint64(entry[8:16])
	if size == 0 || size > maxWIMXML || offset > 1<<62 {
		return nil, errors.New("the Windows image has no readable list of editions")
	}
	data := make([]byte, size)
	if _, err := file.ReadAt(data, int64(offset)); err != nil {
		return nil, err
	}
	units := make([]uint16, len(data)/2)
	for i := range units {
		units[i] = binary.LittleEndian.Uint16(data[2*i:])
	}
	text := strings.TrimPrefix(string(utf16.Decode(units)), "\ufeff")
	var parsed struct {
		Images []struct {
			Index int    `xml:"INDEX,attr"`
			Name  string `xml:"NAME"`
			ID    string `xml:"WINDOWS>EDITIONID"`
		} `xml:"IMAGE"`
	}
	if err := xml.Unmarshal([]byte(text), &parsed); err != nil {
		return nil, fmt.Errorf("read the list of Windows editions: %w", err)
	}
	editions := make([]Edition, 0, len(parsed.Images))
	for _, image := range parsed.Images {
		editions = append(editions, Edition{Index: image.Index, Name: image.Name, ID: image.ID})
	}
	return editions, nil
}
