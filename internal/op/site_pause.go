package op

import (
	"github.com/bestruirui/octopus/internal/model"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Snapshot only this account's bindings in the original base group, including
// split-protocol channels. Never restore against a recycled group ID/name.
func PauseSiteModels(tx *gorm.DB, accountID int, rows []model.SiteModel) error {
	var bindings []model.SiteChannelBinding
	if err := tx.Where("site_account_id=?", accountID).Find(&bindings).Error; err != nil {
		return err
	}
	keys := map[int]string{}
	ids := []int{}
	for _, b := range bindings {
		keys[b.ChannelID], _ = model.ParseSiteChannelBindingKey(b.GroupKey)
		ids = append(ids, b.ChannelID)
	}
	saved := make(map[string][]model.PausedGroupItem)
	if len(ids) > 0 {
		var items []model.GroupItem
		if err := tx.Where("channel_id IN ?", ids).Find(&items).Error; err != nil {
			return err
		}
		names := map[int]string{}
		for _, item := range items {
			if _, ok := names[item.GroupID]; !ok {
				var group model.Group
				if err := tx.Select("id", "name").First(&group, item.GroupID).Error; err != nil {
					return err
				}
				names[item.GroupID] = group.Name
			}
			key := keys[item.ChannelID] + "\x00" + item.ModelName
			saved[key] = append(saved[key], model.PausedGroupItem{GroupID: item.GroupID, GroupName: names[item.GroupID], Priority: item.Priority, Weight: item.Weight})
		}
	}
	for _, row := range rows {
		key := model.NormalizeSiteGroupKey(row.GroupKey)
		pause := model.SiteModelPause{SiteAccountID: accountID, GroupKey: key, ModelName: row.ModelName, Disabled: row.Disabled, ManualOverride: row.ManualOverride, RouteType: row.RouteType, Items: saved[key+"\x00"+row.ModelName]}
		if len(pause.Items) == 0 && !row.Disabled && !row.ManualOverride {
			continue
		}
		columns := []string{"disabled", "manual_override", "route_type"}
		if len(pause.Items) > 0 {
			columns = append(columns, "items")
		}
		if err := tx.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "site_account_id"}, {Name: "group_key"}, {Name: "model_name"}}, DoUpdates: clause.AssignmentColumns(columns)}).Create(&pause).Error; err != nil {
			return err
		}
	}
	return nil
}
