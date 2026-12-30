package op

import (
	"bytes"
	"encoding/json"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/bestruirui/octopus/internal/db"
	"github.com/bestruirui/octopus/internal/model"
	"gorm.io/gorm"
)

func TestSharedLogBlocks(t *testing.T) {
	ctx := setupSiteOpTestDB(t)
	resetRelayLogStateForTest()
	defer resetRelayLogStateForTest()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(settingRefreshCache(ctx))
	conn := db.GetDB()
	part := strings.Repeat("图", 1100) + "needle},"
	req := part + part + "next"
	now := time.Now().Unix()
	for i, ts := range []int64{now - 4*86400, now} {
		must(RelayLogAdd(ctx, model.RelayLog{ID: int64(i + 1), Time: ts, RequestContent: req, ResponseContent: part, Success: true}))
	}
	must(RelayLogFlushPending(ctx))
	resetRelayLogStateForTest()
	check := func(n, refs int) {
		t.Helper()
		var got, sum int
		must(conn.Raw("select count(*),coalesce(sum(refs),0) from relay_log_blocks").Row().Scan(&got, &sum))
		if n != got || refs != sum {
			t.Fatalf("got %d blocks %d refs, want %d %d", got, sum, n, refs)
		}
	}
	check(2, 4)
	if db.LogReader() == db.GetDB() {
		t.Fatal("content search shares writer")
	}
	start := int(now - 5*86400)
	result, err := RelayLogListWithFilter(ctx, RelayLogListFilter{KeywordScope: RelayLogKeywordScopeContent, Keyword: "needle},next", StartTime: &start, IncludeContent: true, WithTotal: true})
	must(err)
	if result.Total != 2 || len(result.Logs) != 2 || result.Logs[0].RequestContent != req || result.Logs[1].ResponseContent != part {
		t.Fatal("cross-block search or reconstruction failed")
	}
	must(SettingSetString(model.SettingKeyRelayLogKeepPeriod, "0"))
	must(RelayLogSaveDBTask(ctx))
	check(2, 4)
	must(SettingSetString(model.SettingKeyRelayLogKeepPeriod, "3"))
	must(RelayLogSaveDBTask(ctx))
	check(2, 2)
	row, err := RelayLogGet(ctx, 2)
	must(err)
	if row.RequestContent != req || row.ResponseContent != part {
		t.Fatal("deletion affected another log")
	}
	var buf bytes.Buffer
	must(DBExportZip(ctx, &buf, true, false))
	zr, err := zipReaderFromBytes(buf.Bytes())
	must(err)
	var exported model.RelayLog
	must(json.Unmarshal([]byte(readZipFile(t, zr, "relay_logs.ndjson")), &exported))
	if exported.RequestContent != req || exported.ResponseContent != part {
		t.Fatal("exported block references instead of bodies")
	}
	must(RelayLogClear(ctx))
	check(0, 0)
	must(conn.Transaction(func(tx *gorm.DB) error {
		n, err := importLogBatch(tx, []model.RelayLog{exported, {ID: exported.ID, RequestContent: "different"}})
		if n != 1 {
			t.Errorf("imported %d", n)
		}
		return err
	}))
	check(2, 2)
	if err := insertLogBatch(conn, []model.RelayLog{{ID: 2, RequestContent: "no orphan"}}); err == nil {
		t.Fatal("duplicate row accepted")
	}
	check(2, 2)
}

func TestLogMigration(t *testing.T) {
	ctx := setupSiteOpTestDB(t)
	conn := db.GetDB().WithContext(ctx)
	req := strings.Repeat("工具调用-abc},", 75000)
	resp := "old plain response"
	row := model.RelayLog{ID: 19, RequestContent: model.PackLogText(req), ResponseContent: resp}
	if err := conn.Create(&row).Error; err != nil {
		t.Fatal(err)
	}
	for _, step := range []struct {
		mode   string
		change bool
	}{{"migrate", true}, {"verify", false}, {"migrate", false}, {"restore", true}, {"restore", false}, {"migrate", true}} {
		changed, err := RewriteLogBody(conn, row.ID, step.mode)
		if err != nil || changed != step.change {
			t.Fatalf("%s changed=%t err=%v", step.mode, changed, err)
		}
		var got model.RelayLog
		if err := conn.First(&got, row.ID).Error; err != nil || got.RequestContent != req || got.ResponseContent != resp {
			t.Fatalf("%s roundtrip: %v", step.mode, err)
		}
	}
	if err := conn.Exec("UPDATE relay_log_blocks SET data='rYWJj'").Error; err != nil {
		t.Fatal(err)
	}
	if _, err := RewriteLogBody(conn, row.ID, "verify"); err == nil {
		t.Fatal("corruption ignored")
	}
	if _, err := RewriteLogBody(conn, row.ID, "restore"); err == nil {
		t.Fatal("overwrote corrupt log")
	}
}

func TestLogStorageBinaryAndReservedStrings(t *testing.T) {
	setupSiteOpTestDB(t)
	conn := db.GetDB()
	raw := strings.Repeat("x", 262143) + "中😀\x00foo\n"
	row := model.RelayLog{ID: 17, RequestContent: raw, ResponseContent: model.LogBlockPrefix + "ignored"}
	if err := insertLogBatch(conn, []model.RelayLog{row}); err != nil {
		t.Fatal(err)
	}
	if _, err := RewriteLogBody(conn, row.ID, "restore"); err != nil {
		t.Fatal(err)
	}
	var got model.RelayLog
	if err := conn.First(&got, row.ID).Error; err != nil || got.RequestContent != raw || got.ResponseContent != row.ResponseContent {
		t.Fatalf("binary roundtrip: %v", err)
	}
}

// Exercise multiple lookup batches and make a small edit in a long history.
// Both requests must still be independently readable in their original order.
func TestLongHistorySharesUnchangedBlocks(t *testing.T) {
	setupSiteOpTestDB(t)
	conn := db.GetDB()
	var blocks []string
	for n := 0; n < 600; n++ {
		blocks = append(blocks, strings.Repeat("a", 2048)+strconv.Itoa(n)+"},")
	}
	a := strings.Join(blocks, "")
	blocks[275] = "changed" + blocks[275]
	b := strings.Join(blocks, "")
	if err := insertLogBatch(conn, []model.RelayLog{{ID: 1, RequestContent: a}, {ID: 2, RequestContent: b}}); err != nil {
		t.Fatal(err)
	}
	var count, shared int
	if err := conn.Raw("SELECT count(*),sum(refs=2) FROM relay_log_blocks").Row().Scan(&count, &shared); err != nil {
		t.Fatal(err)
	}
	if count != 601 || shared != 599 {
		t.Fatalf("got %d distinct, %d shared", count, shared)
	}
	var rows []model.RelayLog
	if err := conn.Order("id").Find(&rows).Error; err != nil || len(rows) != 2 || rows[0].RequestContent != a || rows[1].RequestContent != b {
		t.Fatalf("history readback: %v", err)
	}
}
