package op

import (
	"database/sql"
	"errors"
	"strings"

	"github.com/bestruirui/octopus/internal/model"
	"gorm.io/gorm"
)

func packLogBodies(tx *gorm.DB, row *model.RelayLog) error {
	var err error
	row.RequestContent, err = model.StoreLogBody(tx, row.RequestContent)
	if err != nil {
		return err
	}
	row.ResponseContent, err = model.StoreLogBody(tx, row.ResponseContent)
	return err
}

func insertLogBatch(conn *gorm.DB, batch []model.RelayLog) error {
	return conn.Transaction(func(tx *gorm.DB) error {
		if tx.Dialector.Name() == "sqlite" {
			// Take the write lock before looking up hashes to avoid upgrading a
			// stale read snapshot if the online migration is running.
			if err := tx.Exec("UPDATE relay_log_blocks SET refs=refs WHERE 0").Error; err != nil {
				return err
			}
			for i := range batch {
				if err := packLogBodies(tx, &batch[i]); err != nil {
					return err
				}
			}
		}
		if err := tx.CreateInBatches(&batch, relayLogBatchSize).Error; err != nil {
			return err
		}
		ids := make([]int64, len(batch))
		for i := range batch {
			ids[i] = batch[i].ID
		}
		return model.AggregateRelayUsage(tx, ids)
	})
}

// The caller already holds an import transaction. Skip duplicates before
// allocating blocks, including duplicates within the same dump.
func importLogBatch(tx *gorm.DB, rows []model.RelayLog) (int64, error) {
	if tx.Dialector.Name() != "sqlite" {
		return createDoNothing(tx, rows)
	}
	var count int64
	for _, row := range rows {
		var exists bool
		if err := tx.Raw("SELECT EXISTS(SELECT 1 FROM relay_logs WHERE id=?)", row.ID).Row().Scan(&exists); err != nil {
			return 0, err
		}
		if exists {
			continue
		}
		if err := packLogBodies(tx, &row); err != nil {
			return 0, err
		}
		if err := tx.Create(&row).Error; err != nil {
			return 0, err
		}
		count++
	}
	return count, nil
}

// RewriteLogBody verifies the logical contents before committing the new
// representation. Each row is atomic and a second run can resume safely.
func RewriteLogBody(conn *gorm.DB, id int64, mode string) (bool, error) {
	changed := false
	err := conn.Transaction(func(tx *gorm.DB) error {
		var req, resp string
		err := tx.Raw("SELECT coalesce(request_content,''),coalesce(response_content,'') FROM relay_logs WHERE id=?", id).Row().Scan(&req, &resp)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		oldReq, err := model.ReadLogBody(tx, req)
		if err != nil {
			return err
		}
		oldResp, err := model.ReadLogBody(tx, resp)
		if err != nil {
			return err
		}
		rewrite := func(original, plain string) (string, error) {
			packed := strings.HasPrefix(original, model.LogBlockPrefix)
			switch mode {
			case "migrate":
				if !packed && original != "" {
					return model.StoreLogBody(tx, plain)
				}
			case "restore":
				if packed {
					return model.PackLogText(plain), nil
				}
			case "verify":
			default:
				return "", errors.New("invalid log storage mode")
			}
			return original, nil
		}
		newReq, err := rewrite(req, oldReq)
		if err != nil {
			return err
		}
		newResp, err := rewrite(resp, oldResp)
		if err != nil {
			return err
		}
		if newReq == req && newResp == resp {
			return nil
		}
		res := tx.Exec("UPDATE relay_logs SET request_content=?,response_content=? WHERE id=?", newReq, newResp, id)
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected != 1 {
			return errors.New("log changed during migration")
		}
		var readback model.RelayLog
		if err := tx.Select("id", "request_content", "response_content").First(&readback, id).Error; err != nil {
			return err
		}
		if readback.RequestContent != oldReq || readback.ResponseContent != oldResp {
			return errors.New("log verification failed")
		}
		changed = true
		return nil
	})
	return changed, err
}
