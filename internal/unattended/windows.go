package unattended

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"encoding/xml"
	"fmt"
	"strings"
	"text/template"
	"unicode/utf16"

	"bootimus/internal/models"
)

const maskedSecret = "********"

var windowsTemplate = template.Must(template.New("autounattend").Funcs(template.FuncMap{"xml": escapeXML, "cdata": escapeCDATA}).Parse(`<?xml version="1.0" encoding="utf-8"?>
<unattend xmlns="urn:schemas-microsoft-com:unattend" xmlns:wcm="http://schemas.microsoft.com/WMIConfig/2002/State">
  <settings pass="windowsPE">
    <component name="Microsoft-Windows-International-Core-WinPE" {{.Component}}>
      <SetupUILanguage>
        <UILanguage>{{xml .MediaLanguage}}</UILanguage>
      </SetupUILanguage>
      <InputLocale>{{xml .Keyboard}}</InputLocale>
      <SystemLocale>{{xml .Language}}</SystemLocale>
      <UILanguage>{{xml .MediaLanguage}}</UILanguage>
      <UserLocale>{{xml .Language}}</UserLocale>
    </component>
    <component name="Microsoft-Windows-Setup" {{.Component}}>
{{- if .OnlyDisk}}
      <RunSynchronous>
        <RunSynchronousCommand wcm:action="add">
          <Order>1</Order>
          <Path>cmd.exe /c "echo select disk 0 &gt;X:\d0&amp; echo select disk 1 &gt;X:\d1"</Path>
        </RunSynchronousCommand>
        <RunSynchronousCommand wcm:action="add">
          <Order>2</Order>
          <Path>cmd.exe /c "diskpart /s X:\d0 &gt;nul &amp;&amp; (diskpart /s X:\d1 &gt;nul || exit 0) &amp; echo Bootimus: nothing was erased. This machine does not have exactly one disk, so choose one in the profile. &amp; pause &amp; wpeutil shutdown &amp; ping -n 3600 127.0.0.1 &gt;nul"</Path>
        </RunSynchronousCommand>
      </RunSynchronous>
{{- end}}
      <DiskConfiguration>
        <WillShowUI>OnError</WillShowUI>
        <Disk wcm:action="add">
          <DiskID>{{.Disk}}</DiskID>
          <WillWipeDisk>true</WillWipeDisk>
          <CreatePartitions>
{{- if .UEFI}}
            <CreatePartition wcm:action="add"><Order>1</Order><Type>EFI</Type><Size>300</Size></CreatePartition>
            <CreatePartition wcm:action="add"><Order>2</Order><Type>MSR</Type><Size>16</Size></CreatePartition>
            <CreatePartition wcm:action="add"><Order>3</Order><Type>Primary</Type><Extend>true</Extend></CreatePartition>
{{- else}}
            <CreatePartition wcm:action="add"><Order>1</Order><Type>Primary</Type><Size>500</Size></CreatePartition>
            <CreatePartition wcm:action="add"><Order>2</Order><Type>Primary</Type><Extend>true</Extend></CreatePartition>
{{- end}}
          </CreatePartitions>
          <ModifyPartitions>
{{- if .UEFI}}
            <ModifyPartition wcm:action="add"><Order>1</Order><PartitionID>1</PartitionID><Label>System</Label><Format>FAT32</Format></ModifyPartition>
            <ModifyPartition wcm:action="add"><Order>2</Order><PartitionID>2</PartitionID></ModifyPartition>
            <ModifyPartition wcm:action="add"><Order>3</Order><PartitionID>3</PartitionID><Label>Windows</Label><Letter>C</Letter><Format>NTFS</Format></ModifyPartition>
{{- else}}
            <ModifyPartition wcm:action="add"><Order>1</Order><PartitionID>1</PartitionID><Label>System</Label><Format>NTFS</Format><Active>true</Active></ModifyPartition>
            <ModifyPartition wcm:action="add"><Order>2</Order><PartitionID>2</PartitionID><Label>Windows</Label><Letter>C</Letter><Format>NTFS</Format></ModifyPartition>
{{- end}}
          </ModifyPartitions>
        </Disk>
      </DiskConfiguration>
      <ImageInstall>
        <OSImage>
          <InstallFrom>
            <MetaData wcm:action="add"><Key>/IMAGE/INDEX</Key><Value>{{.EditionIndex}}</Value></MetaData>
          </InstallFrom>
          <InstallTo><DiskID>{{.Disk}}</DiskID><PartitionID>{{if .UEFI}}3{{else}}2{{end}}</PartitionID></InstallTo>
          <WillShowUI>OnError</WillShowUI>
        </OSImage>
      </ImageInstall>
      <UserData>
        <AcceptEula>true</AcceptEula>
        <FullName>{{xml .Owner}}</FullName>
        <ProductKey>
{{- if .ProductKey}}
          <Key>{{xml .ProductKey}}</Key>
{{- end}}
          <WillShowUI>OnError</WillShowUI>
        </ProductKey>
      </UserData>
    </component>
  </settings>
  <settings pass="specialize">
    <component name="Microsoft-Windows-Shell-Setup" {{.Component}}>
      <ComputerName>{{xml .Hostname}}</ComputerName>
      <TimeZone>{{xml .Timezone}}</TimeZone>
    </component>
  </settings>
  <settings pass="oobeSystem">
    <component name="Microsoft-Windows-International-Core" {{.Component}}>
      <InputLocale>{{xml .Keyboard}}</InputLocale>
      <SystemLocale>{{xml .Language}}</SystemLocale>
      <UILanguage>{{xml .MediaLanguage}}</UILanguage>
      <UserLocale>{{xml .Language}}</UserLocale>
    </component>
    <component name="Microsoft-Windows-Shell-Setup" {{.Component}}>
      <TimeZone>{{xml .Timezone}}</TimeZone>
      <OOBE>
        <HideEULAPage>true</HideEULAPage>
        <HideLocalAccountScreen>true</HideLocalAccountScreen>
        <HideOEMRegistrationScreen>true</HideOEMRegistrationScreen>
        <HideOnlineAccountScreens>true</HideOnlineAccountScreens>
        <HideWirelessSetupInOOBE>true</HideWirelessSetupInOOBE>
        <ProtectYourPC>3</ProtectYourPC>
      </OOBE>
      <UserAccounts>
        <LocalAccounts>
{{- range .Accounts}}
          <LocalAccount wcm:action="add">
            <Name>{{xml .Name}}</Name>
            <DisplayName>{{xml .FullName}}</DisplayName>
            <Group>{{if .Admin}}Administrators{{else}}Users{{end}}</Group>
            <Password><Value>{{xml .Password}}</Value><PlainText>false</PlainText></Password>
          </LocalAccount>
{{- end}}
        </LocalAccounts>
      </UserAccounts>
      <AutoLogon>
        <Enabled>true</Enabled>
        <LogonCount>1</LogonCount>
        <Username>{{xml .First.Name}}</Username>
        <Domain>.</Domain>
        <Password><Value>{{xml .First.Password}}</Value><PlainText>false</PlainText></Password>
      </AutoLogon>
      <FirstLogonCommands>
        <SynchronousCommand wcm:action="add">
          <Order>1</Order>
          <CommandLine>{{xml .LogonCommand}}</CommandLine>
          <Description>Finish the Bootimus install</Description>
          <RequiresUserInput>false</RequiresUserInput>
        </SynchronousCommand>
      </FirstLogonCommands>
    </component>
  </settings>
{{- if .Script}}
  <Extensions xmlns="https://bootimus.com/answer-file">
    <Script><![CDATA[{{cdata .Script}}]]></Script>
    <Commands><![CDATA[{{cdata .Commands}}]]></Commands>
  </Extensions>
{{- end}}
</unattend>
`))

type windowsAccount struct {
	Name, FullName, Password string
	Admin                    bool
}

func escapeXML(value string) string {
	var out bytes.Buffer
	xml.EscapeText(&out, []byte(value))
	return out.String()
}

func escapeCDATA(value string) string {
	return strings.ReplaceAll(value, "]]>", "]]]]><![CDATA[>")
}

func encodeWindowsPassword(password string) string {
	units := utf16.Encode([]rune(password + "Password"))
	data := make([]byte, 0, 2*len(units))
	for _, unit := range units {
		data = binary.LittleEndian.AppendUint16(data, unit)
	}
	return base64.StdEncoding.EncodeToString(data)
}

func (m Machine) secret(sealed string, encode func(string) string) (string, error) {
	if sealed == "" {
		return "", nil
	}
	if m.Masked {
		return maskedSecret, nil
	}
	secret, err := m.Vault.Open(sealed)
	if err != nil {
		return "", err
	}
	return encode(secret), nil
}

func (m Machine) edition() (Edition, error) {
	editions := m.Media.Editions
	if m.Setup.Edition == "" {
		if len(editions) > 1 {
			names := make([]string, len(editions))
			for i, edition := range editions {
				names[i] = edition.Name
			}
			return Edition{}, fmt.Errorf("this image has several Windows editions, so choose one in the profile: %s", strings.Join(names, ", "))
		}
		if len(editions) == 1 {
			return editions[0], nil
		}
		return Edition{Index: 1}, nil
	}
	for _, edition := range editions {
		if strings.EqualFold(edition.Name, m.Setup.Edition) {
			return edition, nil
		}
	}
	return Edition{}, fmt.Errorf("this image does not have the edition %q", m.Setup.Edition)
}

func windowsAnswer(m Machine) (string, error) {
	edition, err := m.edition()
	if err != nil {
		return "", err
	}
	key, err := m.secret(m.Setup.ProductKey, func(key string) string { return key })
	if err != nil {
		return "", err
	}
	if key == "" {
		key = edition.SetupKey
	}
	choice, disk := m.disk()
	if choice != models.InstallDiskNamed {
		disk = "0"
	}
	language := m.Media.Language
	if language == "" {
		language = fallbackWinLang
	}
	view := struct {
		Component                                       string
		MediaLanguage, Language, Keyboard, Timezone     string
		Hostname, Owner, Disk, ProductKey, LogonCommand string
		Script, Commands                                string
		EditionIndex                                    int
		OnlyDisk, UEFI                                  bool
		Accounts                                        []windowsAccount
		First                                           windowsAccount
	}{
		Component:     `processorArchitecture="amd64" publicKeyToken="31bf3856ad364e35" language="neutral" versionScope="nonSxS"`,
		MediaLanguage: language, Language: languageTag(m.Setup.Language), Keyboard: keyboardTag(m.Setup.Keyboard),
		Timezone: windowsZones[m.Setup.Timezone], Hostname: windowsHostname(m.Hostname, m.Variables["MAC"]),
		Disk: disk, ProductKey: key, EditionIndex: edition.Index, OnlyDisk: choice == models.InstallDiskOnly, UEFI: m.UEFI,
		LogonCommand: `powershell.exe -NoProfile -ExecutionPolicy Bypass -Command "$f = Join-Path $env:TEMP 'bootimus.ps1'; for ($i = 0; $i -lt 60; $i++) { try { Invoke-WebRequest -UseBasicParsing '` +
			m.DocumentURL + DocumentLogon + `' -OutFile $f; break } catch { Start-Sleep 5 } }; & $f"`,
	}
	if m.Standalone {
		view.Hostname, view.Commands = m.Hostname, m.Setup.Commands
		view.Script = strings.ReplaceAll(m.logonScript(), "\r\n", "\n")
		view.LogonCommand = `powershell.exe -NoProfile -ExecutionPolicy Bypass -Command "$x = New-Object Xml.XmlDocument; $x.Load((Join-Path $env:SystemRoot 'Panther\unattend.xml')); ` +
			`$f = Join-Path $env:TEMP 'bootimus.ps1'; [IO.File]::WriteAllText($f, $x.GetElementsByTagName('Script')[0].InnerText, (New-Object Text.UTF8Encoding $true)); & $f $x.GetElementsByTagName('Commands')[0].InnerText"`
	}
	for _, account := range m.Setup.Accounts {
		password, err := m.secret(account.SealedPassword, encodeWindowsPassword)
		if err != nil {
			return "", err
		}
		entry := windowsAccount{Name: account.Username, FullName: account.FullName, Password: password, Admin: account.Admin}
		if entry.FullName == "" {
			entry.FullName = entry.Name
		}
		view.Accounts = append(view.Accounts, entry)
		if entry.Admin && view.First.Name == "" {
			view.First = entry
		}
	}
	view.Owner = view.First.FullName
	var out strings.Builder
	if err := windowsTemplate.Execute(&out, view); err != nil {
		return "", err
	}
	return out.String(), nil
}

func (m Machine) logonScript() string {
	header, source := "", "[Text.Encoding]::UTF8.GetString([Convert]::FromBase64String('"+base64.StdEncoding.EncodeToString([]byte(m.Setup.Commands))+"'))"
	if m.Standalone {
		header, source = "param([string]$finalCommands)\n", "$finalCommands.Trim()"
	}
	return strings.ReplaceAll(header+fmt.Sprintf(`$callback = '%s'
$status = 'completed'
$message = ''
$log = Join-Path $env:SystemRoot 'Temp\bootimus-install.log'
$commands = %s
if ($commands) {
	$script = Join-Path $env:TEMP 'bootimus-commands.ps1'
	[IO.File]::WriteAllText($script, "$([char]36)ErrorActionPreference = 'Stop'`+"`r`n"+`" + $commands, (New-Object Text.UTF8Encoding $true))
	& powershell.exe -NoProfile -ExecutionPolicy Bypass -File $script *> $log
	if ($LASTEXITCODE -ne 0) {
		$status = 'failed'
		$message = "Windows was installed, but the final commands failed with code $LASTEXITCODE. See $log on the machine"
	}
	Remove-Item -Force $script
}
Remove-Item -Force -ErrorAction SilentlyContinue "$env:SystemRoot\Panther\unattend.xml", "$env:SystemRoot\Panther\unattend-original.xml", "$env:SystemRoot\Panther\Unattend\unattend.xml"
$winlogon = 'HKLM:\SOFTWARE\Microsoft\Windows NT\CurrentVersion\Winlogon'
Set-ItemProperty $winlogon AutoAdminLogon '0'
foreach ($name in 'DefaultPassword', 'AutoLogonCount') {
	Remove-ItemProperty $winlogon $name -ErrorAction SilentlyContinue
}
for ($i = 0; $i -lt 10; $i++) {
	try {
		Invoke-WebRequest -UseBasicParsing ($callback + '&status=' + $status + '&message=' + [Uri]::EscapeDataString($message)) | Out-Null
		break
	} catch {
		Start-Sleep 5
	}
}
Remove-Item -Force $MyInvocation.MyCommand.Path
shutdown.exe /l
`, m.CallbackURL, source), "\n", "\r\n")
}
