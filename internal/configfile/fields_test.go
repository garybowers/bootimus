package configfile

import (
	"reflect"
	"strings"
	"testing"

	"bootimus/internal/models"
)

const rowFields = "ID CreatedAt UpdatedAt DeletedAt "

var fieldRules = []struct {
	model                   interface{}
	exported, secret, local string
}{
	{models.SANTarget{}, "Name Description URI InitiatorIQN CHAPUsername ReverseCHAPUsername", "CHAPPassword ReverseCHAPPassword", rowFields},
	{models.ImageGroup{}, "Name Description ParentID Order Enabled MenuEntries FolderPath", "", rowFields + "Parent"},
	{models.Image{}, "Name Filename Description Enabled Public BootPasswordRequired BootMenuExempt GroupID Order Distro BootMethod BootParams KernelOverride InitrdOverride BootScript AutoInstallEnabled AutoInstallScriptType AutoInstallFile AutoInstallChoices SourceURL Checksum CatalogueID CatalogueRelease Extracted NetbootAvailable",
		"BootPasswordHash BootPasswordRevision BootPasswordSourceAt AutoInstallScript",
		rowFields + "Size MenuPlaced BootCount LastBooted Clients Group KernelPath InitrdPath SquashfsPath ShimPath ExtractionError ExtractedAt SanbootCompatible SanbootHint NetbootRequired NetbootURL InstallWimPath SMBInstallEnabled SMBPatchFingerprint SMBNeedsRepatch SMBUnpatchAvailable ChecksumVerified ChecksumCheckedAt Pending WantedPath UpdateAvailable UpdateVersion UpdateFilename UpdateURL WIMFiles WIMPath WIMIndex BCDPath BootSDIPath"},
	{models.MenuTheme{}, "Title MenuTimeout DefaultMenuItem LockedMenuLocalBoot LockedMenuTimeout MenuEntries BootPasswordRequired", "BootPasswordHash BootPasswordRevision BootPasswordSourceAt", rowFields},
	{models.DeploymentProfile{}, "Name Description ImageFilename AutoInstallFile SANTargetID BootFromSAN BootloaderSet DiskImageID FirstBootAction ShowPublicImages Setup", "", rowFields},
	{models.InstallSetup{}, "System Accounts DiskChoice Disk Layout Language Keyboard Timezone Packages Mirror MirrorChannel Commands Edition", "ProductKey", ""},
	{models.InstallAccount{}, "Username FullName Admin SSHKeys", "PasswordHash SealedPassword", "PasswordMissing"},
	{models.ClientGroup{}, "Name Description Enabled AllowedImages BootloaderSet WOLBroadcastAddr StaggerDelayMillis ProxyDHCPNoVendorOption BMCProtocol IPMIPort IPMIUsername IPMIInsecure AutoInstallFile AutoInstallChoices Variables SANTargetID BootFromSAN ProfileID", "IPMIPassword", rowFields + "Clients"},
	{models.Client{}, "MACAddress Name Description Enabled ShowPublicImages BootloaderSet AllowedImages Static ClientGroupID ProfileID NativeTFTPBootFile BMCProtocol IPMIHost IPMIPort IPMIUsername IPMIInsecure AutoInstallFile AutoInstallChoices Variables SANTargetID BootFromSAN ProxyDHCPNoVendorOption",
		"IPMIPassword EnrollmentToken ConfigPatch",
		rowFields + "LastBoot BootCount Images NextBootImage ClientGroup EnrolledByRuleID EnrolledAt NativeTFTPLastBoot InstallState InstallImage InstallUpdatedAt EnrollmentState ClusterID Cluster NodeImageID ClusterRole InstallDisk TokenExpiresAt ApprovedAt FirstBootDone"},
	{models.EnrolmentRule{}, "Name Priority Enabled MACPrefix ManufacturerContains ProductContains SerialPattern UUIDPrefix Firmware ClientGroupID ProfileID MakeStatic NamePattern", "", rowFields + "MatchCount LastMatchedAt"},
	{models.ScheduledTask{}, "Name Enabled CronExpr ClientGroupID ActionType ActionParam", "", rowFields + "ClientGroup LastRun LastStatus LastError RunCount"},
	{models.BootTool{}, "Name DisplayName Description Version Enabled Order DownloadURL Custom KernelPath InitrdPath BootParams BootMethod ArchiveType DownloadURLBIOS KernelPathBIOS", "", rowFields + "Downloaded DownloadedURL UpdateAvailable UpdateURL"},
	{models.DistroProfile{}, "ProfileID DisplayName Family FilenamePatterns KernelPaths InitrdPaths SquashfsPaths DefaultBootParams BootParamsWithSquashfs AutoInstallType BootMethod PackageMirrors Version", "", rowFields + "Custom"},
	{models.PackageMirrorPreset{}, "ID Name SizeHint Notes PackageMirrorConfig", "", ""},
	{models.PackageMirrorConfig{}, "Format Upstreams Repositories Components Architectures Layout VerifySignatures Keyring KeyURLs TrustedKeys KeyringPackage AllowExpired ClientKey Archive", "", ""},
	{models.PackageMirror{}, "Name Preset Enabled Location PackageMirrorConfig Schedule Parallel BandwidthMbps KeepSnapshots MinFreeGB", "", rowFields + "Leftover Sync"},
	{models.PackageChannel{}, "Name Follow", "", rowFields + "MirrorID SnapshotID PreviousID MovedAt Blocked Digest"},
	{models.HousekeepingSettings{}, "BootLogDays InventoryHistoryDays DiscoveredClientDays AuditLogDays CatalogueCheckOff", "", rowFields + "LastRun LastStatus LastReport"},
}

func TestEveryModelFieldIsClassified(t *testing.T) {
	for _, rule := range fieldRules {
		model := reflect.TypeOf(rule.model)
		known := map[string]bool{}
		for _, name := range strings.Fields(rule.exported + " " + rule.secret + " " + rule.local) {
			known[name] = true
		}
		for i := 0; i < model.NumField(); i++ {
			if name := model.Field(i).Name; !known[name] {
				t.Errorf("%s.%s is new: decide whether the configuration file exports it, leaves it out as a secret or treats it as local to this server", model.Name(), name)
			}
		}
		for _, name := range strings.Fields(rule.exported + " " + rule.secret) {
			if _, ok := model.FieldByName(name); !ok {
				t.Errorf("%s.%s no longer exists", model.Name(), name)
			}
		}
	}
}
