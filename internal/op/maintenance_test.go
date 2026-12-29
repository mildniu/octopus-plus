package op

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/bestruirui/octopus/internal/db"
	"github.com/bestruirui/octopus/internal/model"
)

func TestMaintenanceLogRoundtripAndContentSearch(t *testing.T) {
	ctx := setupSiteOpTestDB(t)
	resetRelayLogStateForTest()
	defer resetRelayLogStateForTest()
	if err := settingRefreshCache(ctx); err != nil {
		t.Fatal(err)
	}
	text := strings.Repeat("中文 content 0123 ", 4000) + "needle764"
	if err := RelayLogAdd(ctx, model.RelayLog{Time: time.Now().Unix(), RequestContent: text, ResponseContent: text, Success: true}); err != nil {
		t.Fatal(err)
	}
	if err := RelayLogFlushPending(ctx); err != nil {
		t.Fatal(err)
	}
	resetRelayLogStateForTest()
	var n int
	if err := db.GetDB().Raw("select length(request_content) from relay_logs limit 1").Scan(&n).Error; err != nil || n < 1 || n >= len(text)/2 {
		t.Fatalf("stored length %d: %v", n, err)
	}
	result, err := RelayLogListWithFilter(ctx, RelayLogListFilter{Keyword: "needle764", KeywordScope: RelayLogKeywordScopeContent, Page: 1, PageSize: 10, IncludeContent: true})
	if err != nil || len(result.Logs) != 1 || result.Logs[0].RequestContent != text || result.Logs[0].ResponseContent != text {
		t.Fatalf("search count %d: %v", len(result.Logs), err)
	}
	entry, err := RelayLogGet(ctx, result.Logs[0].ID)
	if err != nil || entry.RequestContent != text {
		t.Fatal("failed detail roundtrip")
	}
}

func TestMaintenanceStatsRollbackAndMerge(t *testing.T) {
	ctx := setupSiteOpTestDB(t)
	key := siteModelHourlyKey{1, 2, "default", "model"}
	old := siteModelHourlyCache
	defer func() { siteModelHourlyCache = old }()
	siteModelHourlyCache = map[siteModelHourlyKey]*model.StatsSiteModelHourly{key: {Hour: 1, SiteAccountID: 2, GroupKey: "default", ModelName: "model", LastRequestAt: 2, StatsMetrics: model.StatsMetrics{RequestSuccess: 2}}}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if err := StatsSiteModelHourlySaveDB(canceled); err == nil {
		t.Fatal("expected canceled save")
	}
	if len(siteModelHourlyCache) != 1 || siteModelHourlyCache[key].RequestSuccess != 2 {
		t.Fatal("increment lost")
	}
	pending := *siteModelHourlyCache[key]
	siteModelHourlyCache[key].RequestSuccess = 1
	siteModelHourlyCache[key].LastRequestAt = 4
	restoreHourlyRows([]model.StatsSiteModelHourly{pending})
	if err := StatsSiteModelHourlySaveDB(ctx); err != nil {
		t.Fatal(err)
	}
	if err := StatsSiteModelHourlySaveDB(ctx); err != nil {
		t.Fatal(err)
	}
	var row model.StatsSiteModelHourly
	if err := db.GetDB().First(&row).Error; err != nil || row.RequestSuccess != 3 || row.LastRequestAt != 4 {
		t.Fatalf("wrong merge %+v: %v", row, err)
	}
}

func TestMaintenanceRotateLegacyKeepsExtra(t *testing.T) {
	ctx := setupSiteOpTestDB(t)
	_, account := createSiteOpTestSiteAccount(t, ctx, "site", "account")
	if err := db.GetDB().Model(account).Updates(map[string]any{"credential_type": "api_key", "api_key": "sk-old"}).Error; err != nil {
		t.Fatal(err)
	}
	tokens := []model.SiteToken{{SiteAccountID: account.ID, Name: "default", GroupKey: "default", Token: "sk-old", Source: "manual", IsDefault: true}, {SiteAccountID: account.ID, Name: "other", GroupKey: "default", Token: "sk-user", Source: "manual"}}
	if err := db.GetDB().Create(&tokens).Error; err != nil {
		t.Fatal(err)
	}
	newKey := "sk-new"
	saved, err := SiteAccountUpdate(&model.SiteAccountUpdateRequest{ID: account.ID, APIKey: &newKey}, ctx)
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, k := range saved.Tokens {
		seen[k.Token] = true
	}
	if len(saved.Tokens) != 2 || !seen[newKey] || !seen["sk-user"] {
		t.Fatal("rotation affected independent key")
	}
}
