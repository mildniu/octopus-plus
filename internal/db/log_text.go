package db

import (
	"database/sql/driver"
	"fmt"

	"github.com/bestruirui/octopus/internal/model"
	sqlite "github.com/glebarez/go-sqlite"
	"gorm.io/gorm"
)

func init() {
	sqlite.MustRegisterDeterministicScalarFunction("oct_log_blocks", 2, func(_ *sqlite.FunctionContext, args []driver.Value) (driver.Value, error) {
		manifest, _ := args[0].(string)
		data, _ := args[1].(string)
		return model.JoinLogBlocks(manifest, data)
	})
	sqlite.MustRegisterDeterministicScalarFunction("oct_log_text", 1, func(_ *sqlite.FunctionContext, args []driver.Value) (driver.Value, error) {
		if v, ok := args[0].(string); ok {
			return model.UnpackLogText(v), nil
		}
		return args[0], nil
	})
}

// Count owners, not occurrences. A log may reference the same block many times
// in either column. SQLite executes these triggers in the row's transaction.
func EnsureLogBlocks(conn *gorm.DB) error {
	if err := conn.Exec(`CREATE TABLE IF NOT EXISTS relay_log_blocks(
    id INTEGER PRIMARY KEY, digest TEXT NOT NULL UNIQUE, data TEXT NOT NULL,
    refs INTEGER NOT NULL DEFAULT 0 CHECK(refs >= 0))`).Error; err != nil {
		return err
	}
	inc := "UPDATE relay_log_blocks SET refs=refs+1 WHERE id IN (" + logBlockIDs("NEW") + ");"
	dec := "UPDATE relay_log_blocks SET refs=refs-1 WHERE id IN (" + logBlockIDs("OLD") + ");" +
		"DELETE FROM relay_log_blocks WHERE refs=0 AND id IN (" + logBlockIDs("OLD") + ");"
	for _, t := range []struct{ name, event, body string }{
		{"insert", "INSERT", inc}, {"update", "UPDATE OF request_content,response_content", inc + dec}, {"delete", "DELETE", dec},
	} {
		if err := conn.Exec("CREATE TRIGGER IF NOT EXISTS relay_log_blocks_" + t.name + " AFTER " + t.event + " ON relay_logs BEGIN " + t.body + " END").Error; err != nil {
			return err
		}
	}
	return nil
}

func logBlockIDs(alias string) string {
	field := func(name string) string {
		col := alias + "." + name
		return fmt.Sprintf("SELECT value FROM json_each(CASE WHEN %s GLOB '%s*' THEN substr(%s,%d) ELSE '[]' END)", col, model.LogBlockPrefix, col, model.LogBlockOffset+1)
	}
	return field("request_content") + " UNION " + field("response_content")
}
