package migrate

import (
	"github.com/bestruirui/octopus/internal/model"
	"gorm.io/gorm"
)

func init() {
	RegisterAfterAutoMigration(Migration{
		Version: 19,
		Up:      func(db *gorm.DB) error { return model.AggregateRelayUsage(db, nil) },
	})
}
