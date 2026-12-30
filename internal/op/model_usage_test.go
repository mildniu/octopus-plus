package op

import (
	"testing"
	"time"

	"github.com/bestruirui/octopus/internal/db"
	"github.com/bestruirui/octopus/internal/model"
)

func TestModelUsage(t *testing.T) {
	ctx := setupSiteOpTestDB(t)
	conn := db.GetDB()
	now := time.Date(2026, 12, 31, 3, 15, 0, 0, time.FixedZone("CST", 8*3600))
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	load := func(days int, name string) UsageReport {
		t.Helper()
		data, err := ModelUsage(ctx, days, name, now)
		must(err)
		return data
	}
	old := model.RelayLog{ID: 10, Time: now.AddDate(0, 0, -7).Unix(), RequestModelName: "alias", ActualModelName: "a/b", InputTokens: 25}
	must(conn.Create(&old).Error)
	must(model.AggregateRelayUsage(conn, nil))
	must(model.AggregateRelayUsage(conn, nil))
	cache, bill := 80, 20
	logs := []model.RelayLog{
		{ID: 6, Time: now.Unix(), ActualModelName: "a/b", RequestModelName: "alias", InputTokens: 100, BillInputTokens: &bill, CacheReadTokens: &cache, OutputTokens: 12, Success: true, Ftut: 50, UseTime: 100, Cost: 0.25},
		{ID: 5, Time: now.Unix(), RequestModelName: "a/b", UseTime: 300, Ftut: -1},
		{ID: 4, Time: now.Add(-4 * time.Hour).Unix(), RequestModelName: "other"},
	}
	must(insertLogBatch(conn, logs[:1]))
	must(insertLogBatch(conn, logs[1:]))
	if insertLogBatch(conn, logs[:1]) == nil {
		t.Fatal("duplicate accepted")
	}
	rank := load(1, "")
	if len(rank.Models) != 1 || rank.Models[0].ModelName != "a/b" || rank.Hourly != nil {
		t.Fatal(rank)
	}
	detail := load(7, "a/b")
	row := detail.Models[0]
	if row.InputTokens != 100 || row.CacheReadTokens != 80 || row.OutputTokens != 12 || row.RequestsSuccess != 1 || row.RequestsFailed != 1 || row.WaitTimeTotalMS != 400 || row.FtutTotalMS != 50 || row.FtutCount != 1 {
		t.Fatal(row)
	}
	if len(detail.Daily) != 7 || detail.Daily[5].Requests != 0 || detail.Daily[6].Requests != 2 || len(detail.Hourly) != 4 || detail.Hourly[3].Cost != 0.25 {
		t.Fatal(detail)
	}
	all := load(0, "a/b")
	if all.Start != "2026-12-24" || len(all.Daily) != 8 || all.Models[0].InputTokens != 125 {
		t.Fatal(all)
	}
	if len(load(0, "' OR 1=1").Models) != 0 || len(load(7, "").Models) != 2 {
		t.Fatal("wrong model selection")
	}
}

func TestModelUsageStatsBackup(t *testing.T) {
	ctx := setupBackupTestDB(t)
	conn := db.GetDB()
	now := time.Now()
	if err := insertLogBatch(conn, []model.RelayLog{{ID: 42, Time: now.Unix(), RequestModelName: "alpha", Success: true, Ftut: 14}}); err != nil {
		t.Fatal(err)
	}
	dump, err := DBExportAll(ctx, true, true)
	if err != nil || len(dump.ModelUsageHours) != 1 {
		t.Fatal("missing usage in export", err)
	}
	if err := conn.Exec("DELETE FROM model_usage_hours").Error; err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if _, err := DBImportIncremental(ctx, dump); err != nil {
			t.Fatal(err)
		}
	}
	report, err := ModelUsage(ctx, 1, "alpha", now)
	if err != nil || len(report.Models) != 1 || report.Models[0].RequestsSuccess != 1 || report.Models[0].FtutTotalMS != 14 {
		t.Fatal(report, err)
	}
}
