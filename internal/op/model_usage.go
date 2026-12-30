package op

import (
	"context"
	"time"

	"github.com/bestruirui/octopus/internal/db"
	"github.com/bestruirui/octopus/internal/model"
	"gorm.io/gorm"
)

type UsageRank struct {
	CurrentPriceMode string `json:"current_price_mode,omitempty" gorm:"-"`
	ModelName        string `json:"model_name"`
	FirstHour        int64  `json:"-"`
	model.ModelUsageMetrics
}

type UsagePoint struct {
	Label    string  `json:"label"`
	Requests int64   `json:"requests"`
	Cost     float64 `json:"cost"`
}

type UsageReport struct {
	Models []UsageRank  `json:"models"`
	Start  string       `json:"start"`
	End    string       `json:"end"`
	Daily  []UsagePoint `json:"daily,omitempty"`
	Hourly []UsagePoint `json:"hourly,omitempty"`
}

// ModelUsage reports calendar days in the server's timezone, like the dashboard.
// The ranking only needs one row per model. Fetch points only for the drill-down.
func ModelUsage(ctx context.Context, days int, name string, now time.Time) (UsageReport, error) {
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	start := today.AddDate(0, 0, 1-days)
	report := UsageReport{Models: []UsageRank{}, End: today.Format(time.DateOnly)}
	q := db.LogReader().WithContext(ctx).Model(&model.ModelUsageHour{}).Where("hour_bucket <= ?", now.Unix()/3600)
	if days > 0 {
		q = q.Where("hour_bucket >= ?", start.Unix()/3600)
	}
	if name != "" {
		q = q.Where("model_name = ?", name)
	}
	if err := q.Session(&gorm.Session{}).Select("model_name, MIN(hour_bucket) AS first_hour," + model.UsageSums()).Group("model_name").Scan(&report.Models).Error; err != nil {
		return report, err
	}
	if days == 0 {
		start = today
		for _, row := range report.Models {
			t := time.Unix(row.FirstHour*3600, 0).In(now.Location())
			if t.Before(start) {
				start = time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, now.Location())
			}
		}
	}
	report.Start = start.Format(time.DateOnly)
	if name == "" {
		return report, nil
	}

	var rows []struct {
		HourBucket int64
		Requests   int64
		Cost       float64
	}
	if err := q.Select("hour_bucket, requests_success + requests_failed AS requests, cost").Scan(&rows).Error; err != nil {
		return report, err
	}
	daily := map[string]UsagePoint{}
	hourly := map[int64]UsagePoint{}
	for _, row := range rows {
		date := time.Unix(row.HourBucket*3600, 0).In(now.Location()).Format(time.DateOnly)
		p := daily[date]
		p.Requests += row.Requests
		p.Cost += row.Cost
		daily[date] = p
		hourly[row.HourBucket] = UsagePoint{Requests: row.Requests, Cost: row.Cost}
	}
	for d := start; !d.After(today); d = d.AddDate(0, 0, 1) {
		key := d.Format(time.DateOnly)
		point := daily[key]
		point.Label = key
		report.Daily = append(report.Daily, point)
	}
	for h := today; !h.After(now); h = h.Add(time.Hour) {
		point := hourly[h.Unix()/3600]
		point.Label = h.Format("15:04")
		report.Hourly = append(report.Hourly, point)
	}
	return report, nil
}
