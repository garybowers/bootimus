package replica

import (
	"fmt"
	"slices"

	"bootimus/internal/menulayout"
	"bootimus/internal/models"
)

func mapMenuEntries(entries models.StringSlice, groups map[uint]uint) models.StringSlice {
	var mapped models.StringSlice
	for _, key := range entries {
		if id, ok := menulayout.GroupID(key); ok {
			local, known := groups[id]
			if !known {
				continue
			}
			key = menulayout.GroupKey(local)
		}
		mapped = append(mapped, key)
	}
	return mapped
}

func (s *Syncer) syncSubmenuEntries(remote []models.ImageGroup, run *syncRun) (int, error) {
	local, err := s.deps.Store.ListImageGroups()
	if err != nil {
		return 0, err
	}
	current := map[uint]models.StringSlice{}
	for _, group := range local {
		current[group.ID] = group.MenuEntries
	}
	changes := map[uint]models.StringSlice{}
	for _, group := range remote {
		id := run.imageGroups[group.ID]
		if entries := mapMenuEntries(group.MenuEntries, run.imageGroups); !slices.Equal(current[id], entries) {
			changes[id] = entries
		}
	}
	if len(changes) == 0 {
		return 0, nil
	}
	if err := s.deps.Store.SaveMenuLayout(&models.MenuLayout{Entries: changes}); err != nil {
		return 0, fmt.Errorf("save submenu entries: %w", err)
	}
	return len(changes), nil
}
