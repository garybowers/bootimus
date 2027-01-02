package configfile

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"strings"

	"bootimus/internal/autoinstall"
	"bootimus/internal/models"
	"bootimus/internal/pathsafe"
	"bootimus/internal/storage"
	"bootimus/internal/unattended"
)

var ErrChanged = errors.New("the configuration has changed since this import was reviewed; review it again")

type Problem struct {
	Item    string `json:"item,omitempty"`
	Message string `json:"message"`
}

func (p Problem) String() string {
	if p.Item == "" {
		return p.Message
	}
	return p.Item + ": " + p.Message
}

type InvalidError struct {
	Problems []Problem
}

func (e *InvalidError) Error() string {
	texts := make([]string, len(e.Problems))
	for i, p := range e.Problems {
		texts[i] = p.String()
	}
	return strings.Join(texts, "; ")
}

type ImportOptions struct {
	Library            *autoinstall.Library
	Vault              *unattended.Vault
	ISODir             string
	BootloaderSetKnown func(name string) bool
	DownloadISOs       bool
	Prune              bool
	Apply              bool
	Revision           string
}

type Result struct {
	Revision string   `json:"revision"`
	Applied  bool     `json:"applied"`
	Changes  []Change `json:"changes"`
	Extra    []Item   `json:"extra"`
	Kept     []Item   `json:"kept"`
	Notes    []Note   `json:"notes"`
	Waiting  int      `json:"waiting"`

	Requested int `json:"-"`
}

func (r *Result) Count(action string) int {
	count := 0
	for _, c := range r.Changes {
		if c.Action == action {
			count++
		}
	}
	return count
}

func (r *Result) Touches(section string) []Item {
	var items []Item
	for _, c := range r.Changes {
		if c.Section == section {
			items = append(items, c.Item)
		}
	}
	return items
}

type importer struct {
	store    storage.Storage
	document *Document
	options  ImportOptions
	before   *state
	listed   map[string]bool
	problems []Problem
	notes    []Note
	extra    []Item
	kept     []Item
	waiting  int
	asked    int

	imageGroups        map[string]uint
	sanTargets         map[string]uint
	profiles           map[string]uint
	clientGroups       map[string]uint
	diskImages         map[string]uint
	images             map[string]*models.Image
	autoInstallFiles   map[string]bool
	autoInstallChanges []fileChange
}

type fileChange struct {
	distro, filename, content string
	remove                    bool
}

func Import(store storage.Storage, document *Document, options ImportOptions) (*Result, error) {
	var result *Result
	var files []fileChange
	run := func(tx storage.Storage) error {
		im := &importer{store: tx, document: document, options: options, listed: map[string]bool{}}
		var err error
		result, err = im.run()
		files = im.autoInstallChanges
		return err
	}
	if !options.Apply {
		if err := rolledBack(store, run); err != nil {
			return nil, err
		}
		return result, nil
	}
	if err := store.Transaction(run); err != nil {
		return nil, err
	}
	result.Applied = true
	for _, file := range files {
		if err := file.apply(options.Library); err != nil {
			return result, fmt.Errorf("the settings were imported, but the auto-install file %s/%s was not: %w", file.distro, file.filename, err)
		}
	}
	return result, nil
}

func (f fileChange) apply(library *autoinstall.Library) error {
	if f.remove {
		return library.Delete(f.distro, f.filename)
	}
	if err := library.Write(f.distro, f.filename, f.content); err != nil {
		return err
	}
	return library.DeleteSettings(f.distro, f.filename)
}

func (im *importer) run() (*Result, error) {
	before, err := read(im.store, true)
	if err != nil {
		return nil, err
	}
	im.before = before
	revision, err := revisionOf(before.document)
	if err != nil {
		return nil, err
	}
	if im.options.Revision != "" && im.options.Revision != revision {
		return nil, ErrChanged
	}
	for _, path := range im.document.SecretsOmitted {
		im.listed[path] = true
	}
	if im.checkDuplicates(); len(im.problems) > 0 {
		return nil, &InvalidError{Problems: im.problems}
	}
	if err := im.loadNames(); err != nil {
		return nil, err
	}
	fileChanges, err := im.planAutoInstallFiles()
	if err != nil {
		return nil, err
	}
	for _, step := range []func() error{
		im.importSANTargets, im.importDistroProfiles, im.importTools, im.importImageGroups, im.importImages, im.importMenu,
		im.importDeploymentProfiles, im.importClientGroups, im.importClients, im.importEnrolmentRules, im.importSchedules,
		im.importMirrors, im.importHousekeeping,
	} {
		if err := step(); err != nil {
			return nil, err
		}
	}
	if len(im.problems) > 0 {
		return nil, &InvalidError{Problems: im.problems}
	}
	if err := im.findExtra(); err != nil {
		return nil, err
	}
	after, err := read(im.store, true)
	if err != nil {
		return nil, err
	}
	changes, err := diff(before.document, after.document)
	if err != nil {
		return nil, err
	}
	im.noteSecrets(after)
	return &Result{
		Revision: revision, Changes: append(changes, fileChanges...), Extra: orEmpty(im.extra), Kept: orEmpty(im.kept), Notes: orEmpty(im.notes), Waiting: im.waiting, Requested: im.asked,
	}, nil
}

func orEmpty[T any](items []T) []T {
	if items == nil {
		return []T{}
	}
	return items
}

func revisionOf(document *Document) (string, error) {
	data, err := document.Marshal()
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:16]), nil
}

func (im *importer) problem(section, name string, err error) {
	im.problems = append(im.problems, Problem{Item: strings.TrimSuffix(section+"/"+name, "/"), Message: err.Error()})
}

func (im *importer) note(code, section, name, detail string) {
	note := Note{Code: code, Item: Item{Section: section, Key: name, Name: name}, Detail: detail}
	for _, existing := range im.notes {
		if existing.Code == note.Code && existing.Item == note.Item && existing.Detail == note.Detail {
			return
		}
	}
	note.Message = note.text()
	im.notes = append(im.notes, note)
}

func (im *importer) checkDuplicates() {
	repeatable := map[string]bool{"enrolment_rules": true, "schedules": true}
	for _, s := range im.document.sections() {
		if repeatable[s.name] {
			continue
		}
		for _, e := range s.entries {
			if e.copy == 2 {
				im.problem(s.name, e.Key, errors.New("is listed twice"))
			}
		}
	}
}

func invert(names map[uint]string) map[string]uint {
	ids := make(map[string]uint, len(names))
	for id, name := range names {
		if current, taken := ids[name]; !taken || id < current {
			ids[name] = id
		}
	}
	return ids
}

func (im *importer) loadNames() error {
	im.imageGroups = invert(im.before.imageGroups)
	im.sanTargets = invert(im.before.sanTargets)
	im.profiles = invert(im.before.profiles)
	im.clientGroups = invert(im.before.clientGroups)
	im.diskImages = invert(im.before.diskImages)
	im.images = map[string]*models.Image{}
	images, err := im.store.ListImages()
	if err != nil {
		return err
	}
	for _, image := range images {
		image.Group = nil
		im.images[image.Filename] = image
	}
	return nil
}

func declared[T any](items []T, name string, nameOf func(T) string) bool {
	for _, item := range items {
		if nameOf(item) == name {
			return true
		}
	}
	return false
}

func (im *importer) reference(section, item, what, name string, ids map[string]uint, inFile bool) *uint {
	if name == "" {
		return nil
	}
	if id, ok := ids[name]; ok {
		return &id
	}
	if !inFile {
		im.problem(section, item, fmt.Errorf("there is no %s called %q", what, name))
	}
	return nil
}

func (im *importer) sanTarget(section, item, name string) *uint {
	return im.reference(section, item, "SAN target", name, im.sanTargets, declared(im.document.SANTargets, name, func(t SANTarget) string { return t.Name }))
}

func (im *importer) profile(section, item, name string) *uint {
	return im.reference(section, item, "deployment profile", name, im.profiles, declared(im.document.DeploymentProfiles, name, func(p DeploymentProfile) string { return p.Name }))
}

func (im *importer) clientGroup(section, item, name string) *uint {
	return im.reference(section, item, "client group", name, im.clientGroups, declared(im.document.ClientGroups, name, func(g ClientGroup) string { return g.Name }))
}

func (im *importer) checkBootloaderSet(section, item, set string) {
	if set == "" {
		return
	}
	if !pathsafe.Segment(set) {
		im.problem(section, item, fmt.Errorf("%q is not a bootloader set name", set))
		return
	}
	if im.options.BootloaderSetKnown != nil && !im.options.BootloaderSetKnown(set) {
		im.note(NoteBootloaderSet, section, item, set)
	}
}

func (im *importer) checkAutoInstall(section, item, file string, choices []string) {
	if err := autoinstall.CheckChoices(choices); err != nil {
		im.problem(section, item, err)
		return
	}
	for _, path := range append([]string{file}, choices...) {
		if path != "" && !im.autoInstallFiles[path] {
			im.note(NoteAutoInstallFile, section, item, path)
		}
	}
}

func (im *importer) planAutoInstallFiles() ([]Change, error) {
	im.autoInstallFiles = map[string]bool{}
	var stored []AutoInstallFile
	if im.options.Library != nil {
		var err error
		if stored, err = readAutoInstallFiles(im.options.Library); err != nil {
			return nil, err
		}
	}
	current := map[string]string{}
	for _, file := range stored {
		current[file.Path] = file.Content
		im.autoInstallFiles[file.Path] = true
	}
	if im.document.AutoInstallFiles == nil {
		return nil, nil
	}
	if im.options.Library == nil {
		im.problem("auto_install_files", "", errors.New("the auto-install library is not available"))
		return nil, nil
	}
	var changes []Change
	wanted := map[string]bool{}
	for _, file := range im.document.AutoInstallFiles {
		distro, filename, ok := strings.Cut(file.Path, "/")
		if !ok || !pathsafe.Segment(distro) || !pathsafe.Segment(filename) || strings.HasPrefix(distro, ".") || strings.HasPrefix(filename, ".") {
			im.problem("auto_install_files", file.Path, errors.New("the path must be a distribution and a file name, such as ubuntu/web.yaml"))
			continue
		}
		wanted[file.Path] = true
		im.autoInstallFiles[file.Path] = true
		content, exists := current[file.Path]
		if exists && content == file.Content {
			continue
		}
		change := Change{Item: Item{Section: "auto_install_files", Key: file.Path, Name: file.Path}, Action: ActionAdd}
		if exists {
			change.Action, change.Fields = ActionChange, []FieldChange{{Field: "content", Long: true}}
		}
		changes = append(changes, change)
		im.autoInstallChanges = append(im.autoInstallChanges, fileChange{distro: distro, filename: filename, content: file.Content})
	}
	for _, file := range stored {
		if wanted[file.Path] {
			continue
		}
		item := Item{Section: "auto_install_files", Key: file.Path, Name: file.Path}
		im.extra = append(im.extra, item)
		if im.options.Prune {
			distro, filename, _ := strings.Cut(file.Path, "/")
			delete(im.autoInstallFiles, file.Path)
			changes = append(changes, Change{Item: item, Action: ActionDelete})
			im.autoInstallChanges = append(im.autoInstallChanges, fileChange{distro: distro, filename: filename, remove: true})
		}
	}
	return changes, nil
}

func (im *importer) onDisk(filename string) bool {
	path, ok := pathsafe.Join(im.options.ISODir, filename)
	if !ok {
		return false
	}
	_, err := os.Stat(path)
	return err == nil
}

func newRevision() (string, error) {
	var nonce [16]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return "", fmt.Errorf("generate boot password revision: %w", err)
	}
	return hex.EncodeToString(nonce[:]), nil
}

func protect(required bool, currentRequired *bool, hash, revision *string) error {
	if was := *currentRequired || *hash != ""; was == required {
		*currentRequired = required
		return nil
	}
	*currentRequired = required
	if !required {
		*hash = ""
	}
	var err error
	*revision, err = newRevision()
	return err
}

func orDefault(value *bool) bool { return value == nil || *value }
