package db

import (
	"database/sql/driver"
	"github.com/bestruirui/octopus/internal/model"
	sqlite "github.com/glebarez/go-sqlite"
)

func init() {
	sqlite.MustRegisterDeterministicScalarFunction("oct_log_text", 1, func(_ *sqlite.FunctionContext, args []driver.Value) (driver.Value, error) {
		if v, ok := args[0].(string); ok {
			return model.UnpackLogText(v), nil
		}
		return args[0], nil
	})
}
