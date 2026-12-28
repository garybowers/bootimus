package unattended

import (
	"cmp"
	"slices"
	"strings"
)

type Choice struct {
	Value string `json:"value"`
	Label string `json:"label"`
}

type region struct {
	value, label, tag string
}

var languages = []region{
	{"en_GB", "English (United Kingdom)", "en-GB"},
	{"en_US", "English (United States)", "en-US"},
	{"en_AU", "English (Australia)", "en-AU"},
	{"en_CA", "English (Canada)", "en-CA"},
	{"en_IE", "English (Ireland)", "en-IE"},
	{"en_NZ", "English (New Zealand)", "en-NZ"},
	{"cs_CZ", "Čeština", "cs-CZ"},
	{"da_DK", "Dansk", "da-DK"},
	{"de_DE", "Deutsch (Deutschland)", "de-DE"},
	{"de_AT", "Deutsch (Österreich)", "de-AT"},
	{"de_CH", "Deutsch (Schweiz)", "de-CH"},
	{"el_GR", "Ελληνικά", "el-GR"},
	{"es_ES", "Español (España)", "es-ES"},
	{"es_MX", "Español (México)", "es-MX"},
	{"fr_FR", "Français (France)", "fr-FR"},
	{"fr_BE", "Français (Belgique)", "fr-BE"},
	{"fr_CA", "Français (Canada)", "fr-CA"},
	{"fr_CH", "Français (Suisse)", "fr-CH"},
	{"it_IT", "Italiano", "it-IT"},
	{"hu_HU", "Magyar", "hu-HU"},
	{"nl_NL", "Nederlands", "nl-NL"},
	{"nl_BE", "Nederlands (België)", "nl-BE"},
	{"nb_NO", "Norsk bokmål", "nb-NO"},
	{"pl_PL", "Polski", "pl-PL"},
	{"pt_BR", "Português (Brasil)", "pt-BR"},
	{"pt_PT", "Português (Portugal)", "pt-PT"},
	{"ro_RO", "Română", "ro-RO"},
	{"ru_RU", "Русский", "ru-RU"},
	{"fi_FI", "Suomi", "fi-FI"},
	{"sv_SE", "Svenska", "sv-SE"},
	{"tr_TR", "Türkçe", "tr-TR"},
	{"uk_UA", "Українська", "uk-UA"},
	{"ja_JP", "日本語", "ja-JP"},
	{"ko_KR", "한국어", "ko-KR"},
	{"zh_CN", "简体中文", "zh-CN"},
	{"zh_TW", "繁體中文", "zh-TW"},
}

var keyboards = []region{
	{"gb", "English (UK)", "en-GB"},
	{"us", "English (US)", "en-US"},
	{"be", "Belgian", "nl-BE"},
	{"br", "Portuguese (Brazil)", "pt-BR"},
	{"ch", "Swiss", "de-CH"},
	{"cz", "Czech", "cs-CZ"},
	{"dk", "Danish", "da-DK"},
	{"nl", "Dutch", "nl-NL"},
	{"fi", "Finnish", "fi-FI"},
	{"fr", "French", "fr-FR"},
	{"de", "German", "de-DE"},
	{"gr", "Greek", "el-GR"},
	{"hu", "Hungarian", "hu-HU"},
	{"it", "Italian", "it-IT"},
	{"jp", "Japanese", "ja-JP"},
	{"no", "Norwegian", "nb-NO"},
	{"pl", "Polish", "pl-PL"},
	{"pt", "Portuguese", "pt-PT"},
	{"ro", "Romanian", "ro-RO"},
	{"ru", "Russian", "ru-RU"},
	{"es", "Spanish", "es-ES"},
	{"se", "Swedish", "sv-SE"},
	{"tr", "Turkish", "tr-TR"},
	{"ua", "Ukrainian", "uk-UA"},
}

var consoleKeymaps = map[string]string{
	"gb": "uk", "be": "be-latin1", "br": "br-abnt2", "ch": "sg", "cz": "cz-lat2", "de": "de-latin1", "dk": "dk-latin1",
	"fr": "fr-latin1", "it": "it", "jp": "jp106", "no": "no-latin1", "pt": "pt-latin1", "se": "sv-latin1", "tr": "trq", "ua": "ua-utf",
}

var windowsZones = map[string]string{
	"UTC": "UTC", "Etc/UTC": "UTC",
	"Europe/London": "GMT Standard Time", "Europe/Dublin": "GMT Standard Time", "Europe/Lisbon": "GMT Standard Time",
	"Europe/Amsterdam": "W. Europe Standard Time", "Europe/Berlin": "W. Europe Standard Time", "Europe/Oslo": "W. Europe Standard Time",
	"Europe/Rome": "W. Europe Standard Time", "Europe/Stockholm": "W. Europe Standard Time", "Europe/Vienna": "W. Europe Standard Time",
	"Europe/Zurich": "W. Europe Standard Time", "Europe/Luxembourg": "W. Europe Standard Time",
	"Europe/Brussels": "Romance Standard Time", "Europe/Copenhagen": "Romance Standard Time", "Europe/Madrid": "Romance Standard Time", "Europe/Paris": "Romance Standard Time",
	"Europe/Belgrade": "Central Europe Standard Time", "Europe/Bratislava": "Central Europe Standard Time", "Europe/Budapest": "Central Europe Standard Time",
	"Europe/Ljubljana": "Central Europe Standard Time", "Europe/Prague": "Central Europe Standard Time",
	"Europe/Sarajevo": "Central European Standard Time", "Europe/Skopje": "Central European Standard Time", "Europe/Warsaw": "Central European Standard Time", "Europe/Zagreb": "Central European Standard Time",
	"Europe/Athens": "GTB Standard Time", "Europe/Bucharest": "GTB Standard Time",
	"Europe/Helsinki": "FLE Standard Time", "Europe/Kyiv": "FLE Standard Time", "Europe/Kiev": "FLE Standard Time", "Europe/Riga": "FLE Standard Time",
	"Europe/Sofia": "FLE Standard Time", "Europe/Tallinn": "FLE Standard Time", "Europe/Vilnius": "FLE Standard Time",
	"Europe/Istanbul": "Turkey Standard Time", "Europe/Minsk": "Belarus Standard Time", "Europe/Moscow": "Russian Standard Time",
	"America/New_York": "Eastern Standard Time", "America/Toronto": "Eastern Standard Time", "America/Chicago": "Central Standard Time",
	"America/Winnipeg": "Central Standard Time", "America/Denver": "Mountain Standard Time", "America/Edmonton": "Mountain Standard Time",
	"America/Phoenix": "US Mountain Standard Time", "America/Los_Angeles": "Pacific Standard Time", "America/Vancouver": "Pacific Standard Time",
	"America/Anchorage": "Alaskan Standard Time", "Pacific/Honolulu": "Hawaiian Standard Time", "America/Halifax": "Atlantic Standard Time",
	"America/St_Johns": "Newfoundland Standard Time", "America/Mexico_City": "Central Standard Time (Mexico)", "America/Bogota": "SA Pacific Standard Time",
	"America/Lima": "SA Pacific Standard Time", "America/Santiago": "Pacific SA Standard Time", "America/Sao_Paulo": "E. South America Standard Time",
	"America/Argentina/Buenos_Aires": "Argentina Standard Time",
	"Africa/Cairo":                   "Egypt Standard Time", "Africa/Johannesburg": "South Africa Standard Time", "Africa/Lagos": "W. Central Africa Standard Time",
	"Africa/Nairobi": "E. Africa Standard Time", "Africa/Casablanca": "Morocco Standard Time",
	"Asia/Jerusalem": "Israel Standard Time", "Asia/Riyadh": "Arab Standard Time", "Asia/Dubai": "Arabian Standard Time",
	"Asia/Karachi": "Pakistan Standard Time", "Asia/Kolkata": "India Standard Time", "Asia/Dhaka": "Bangladesh Standard Time",
	"Asia/Bangkok": "SE Asia Standard Time", "Asia/Jakarta": "SE Asia Standard Time", "Asia/Ho_Chi_Minh": "SE Asia Standard Time",
	"Asia/Shanghai": "China Standard Time", "Asia/Hong_Kong": "China Standard Time", "Asia/Singapore": "Singapore Standard Time",
	"Asia/Kuala_Lumpur": "Singapore Standard Time", "Asia/Manila": "Singapore Standard Time", "Asia/Taipei": "Taipei Standard Time",
	"Asia/Tokyo": "Tokyo Standard Time", "Asia/Seoul": "Korea Standard Time",
	"Australia/Perth": "W. Australia Standard Time", "Australia/Adelaide": "Cen. Australia Standard Time", "Australia/Darwin": "AUS Central Standard Time",
	"Australia/Brisbane": "E. Australia Standard Time", "Australia/Sydney": "AUS Eastern Standard Time", "Australia/Melbourne": "AUS Eastern Standard Time",
	"Australia/Hobart": "Tasmania Standard Time", "Pacific/Auckland": "New Zealand Standard Time",
}

func choices(regions []region) []Choice {
	list := make([]Choice, len(regions))
	for i, r := range regions {
		list[i] = Choice{Value: r.value, Label: r.label}
	}
	return list
}

func Languages() []Choice { return choices(languages) }

func Keyboards() []Choice { return choices(keyboards) }

func WindowsTimezones() []string {
	zones := make([]string, 0, len(windowsZones))
	for zone := range windowsZones {
		zones = append(zones, zone)
	}
	slices.SortFunc(zones, func(a, b string) int { return cmp.Compare(a, b) })
	return zones
}

func findRegion(regions []region, value string) (region, bool) {
	i := slices.IndexFunc(regions, func(r region) bool { return r.value == value })
	if i < 0 {
		return region{}, false
	}
	return regions[i], true
}

func languageTag(language string) string {
	if r, ok := findRegion(languages, language); ok {
		return r.tag
	}
	return strings.ReplaceAll(language, "_", "-")
}

func keyboardTag(keyboard string) string {
	r, _ := findRegion(keyboards, keyboard)
	return r.tag
}

func consoleKeymap(keyboard string) string {
	if keymap, ok := consoleKeymaps[keyboard]; ok {
		return keymap
	}
	return keyboard
}
