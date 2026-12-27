package mirror

import (
	"fmt"
	"slices"

	"bootimus/internal/models"
)

type Preset struct {
	Profile     string `json:"profile"`
	ProfileName string `json:"profile_name"`
	Custom      bool   `json:"custom"`
	models.PackageMirrorPreset
}

func PresetsFrom(profiles []*models.DistroProfile) []Preset {
	presets := []Preset{}
	for _, custom := range []bool{true, false} {
		for _, profile := range profiles {
			if profile.Custom != custom {
				continue
			}
			for _, preset := range profile.PackageMirrors {
				if slices.ContainsFunc(presets, func(p Preset) bool { return p.ID == preset.ID }) {
					continue
				}
				presets = append(presets, Preset{Profile: profile.ProfileID, ProfileName: profile.DisplayName, Custom: profile.Custom, PackageMirrorPreset: preset})
			}
		}
	}
	slices.SortStableFunc(presets, func(a, b Preset) int {
		if a.Profile < b.Profile {
			return -1
		}
		if a.Profile > b.Profile {
			return 1
		}
		return 0
	})
	return presets
}

func FromPreset(preset models.PackageMirrorPreset, name string) *models.PackageMirror {
	if name == "" {
		name = preset.ID
	}
	return &models.PackageMirror{
		Name:                name,
		Preset:              preset.ID,
		Enabled:             true,
		PackageMirrorConfig: preset.PackageMirrorConfig,
		Parallel:            DefaultParallel,
		KeepSnapshots:       DefaultKeepSnapshots,
		MinFreeGB:           DefaultMinFreeGB,
	}
}

func ToPreset(m *models.PackageMirror) models.PackageMirrorPreset {
	return models.PackageMirrorPreset{ID: m.Name, Name: m.Name, PackageMirrorConfig: m.PackageMirrorConfig}
}

func ValidatePresets(presets []models.PackageMirrorPreset) error {
	seen := map[string]bool{}
	for _, preset := range presets {
		if seen[preset.ID] {
			return fmt.Errorf("package mirror preset %q is listed twice", preset.ID)
		}
		seen[preset.ID] = true
		if preset.Name == "" {
			return fmt.Errorf("package mirror preset %q needs a name", preset.ID)
		}
		candidate := FromPreset(preset, "")
		Normalise(candidate)
		if err := Validate(candidate); err != nil {
			return fmt.Errorf("package mirror preset %q: %w", preset.ID, err)
		}
	}
	return nil
}
