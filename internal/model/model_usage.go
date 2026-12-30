package model

import (
	"strings"

	"gorm.io/gorm"
)

// ModelUsageHour counts completed relay requests, not individual upstream attempts.
type ModelUsageHour struct {
	HourBucket int64  `json:"hour_bucket" gorm:"primaryKey;autoIncrement:false"`
	ModelName  string `json:"model_name" gorm:"primaryKey;size:512;index"`
	ModelUsageMetrics
}

type ModelUsageMetrics struct {
	InputTokens      int64   `json:"input_tokens"`
	OutputTokens     int64   `json:"output_tokens"`
	CacheReadTokens  int64   `json:"cache_read_tokens"`
	CacheWriteTokens int64   `json:"cache_write_tokens"`
	Cost             float64 `json:"cost"`
	RequestsSuccess  int64   `json:"requests_success"`
	RequestsFailed   int64   `json:"requests_failed"`
	WaitTimeTotalMS  int64   `json:"wait_time_total_ms"`
	FtutTotalMS      int64   `json:"ftut_total_ms"`
	FtutCount        int64   `json:"ftut_count"`
}

const usageColumns = "input_tokens,output_tokens,cache_read_tokens,cache_write_tokens,cost,requests_success,requests_failed,wait_time_total_ms,ftut_total_ms,ftut_count"

func UsageSums() string {
	sums := []string{}
	for _, col := range strings.Split(usageColumns, ",") {
		sums = append(sums, "SUM("+col+") AS "+col)
	}
	return strings.Join(sums, ",")
}

// AggregateRelayUsage runs in the log insert transaction. A nil ID slice is
// reserved for the initial migration, which can safely be retried. Never read
// serialized attempts or bodies, or assume that IDs finish in increasing order.
func AggregateRelayUsage(tx *gorm.DB, ids []int64) error {
	if ids != nil && len(ids) == 0 {
		return nil
	}
	mysql := tx.Dialector.Name() == "mysql"
	hour := "time / 3600"
	name := "COALESCE(NULLIF(TRIM(actual_model_name),''),NULLIF(TRIM(request_model_name),''),'(unknown)')"
	if mysql {
		hour = "time DIV 3600"
	}
	if tx.Dialector.Name() != "sqlite" {
		// Protect the log insert from unbounded client-supplied model names.
		name = "LEFT(" + name + ",512)"
	}
	sql := "INSERT INTO model_usage_hours (hour_bucket,model_name," + usageColumns + ") SELECT " + hour + "," + name + `,
        SUM(COALESCE(bill_input_tokens + COALESCE(cache_read_tokens,0) + COALESCE(cache_write_tokens,0),input_tokens,0)),
        SUM(COALESCE(output_tokens,0)),SUM(COALESCE(cache_read_tokens,0)),SUM(COALESCE(cache_write_tokens,0)),
        SUM(COALESCE(cost,0)),SUM(CASE WHEN success THEN 1 ELSE 0 END),SUM(CASE WHEN success THEN 0 ELSE 1 END),
        SUM(COALESCE(use_time,0)),SUM(CASE WHEN ftut>0 THEN ftut ELSE 0 END),SUM(CASE WHEN ftut>0 THEN 1 ELSE 0 END)
        FROM relay_logs WHERE time>0`
	var args []any
	if ids != nil {
		sql += " AND id IN ?"
		args = append(args, ids)
	}
	sql += " GROUP BY 1,2"
	if mysql {
		sql += " ON DUPLICATE KEY UPDATE "
	} else {
		sql += " ON CONFLICT(hour_bucket,model_name) DO UPDATE SET "
	}
	updates := []string{}
	for _, col := range strings.Split(usageColumns, ",") {
		value := "excluded." + col
		if mysql {
			value = "VALUES(" + col + ")"
		}
		if ids != nil {
			value = "model_usage_hours." + col + "+" + value
		}
		updates = append(updates, col+"="+value)
	}
	return tx.Exec(sql+strings.Join(updates, ","), args...).Error
}
