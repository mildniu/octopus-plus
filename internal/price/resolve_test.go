package price

import (
	"context"
	"encoding/json"
	"math"
	"path/filepath"
	"testing"

	"github.com/bestruirui/octopus/internal/db"
	"github.com/bestruirui/octopus/internal/model"
	"github.com/bestruirui/octopus/internal/op"
)

func TestCatalogAndConfirmation(t *testing.T) {
	var raw map[string]catalogProvider
	err := json.Unmarshal([]byte(`{
		"xiaomi":{"models":{"m":{"id":"MiMo-Test","cost":{"input":1,"output":3,"cache_read":0.1}}}},
		"alibaba":{"models":{"d":{"id":"deepseek-test","cost":{"input":2}}}},
		"other":{"models":{
			"d":{"id":"deepseek-test","cost":{"output":4}},
			"m":{"id":"mimo-test","cost":{"input":99}},
			"empty":{"id":"empty-test","cost":{}},
			"cache":{"id":"cache-test","cost":{"cache_read":2}},
			"negative":{"id":"bad-test","cost":{"input":-1,"output":3}}
		}}
	}`), &raw)
	if err != nil {
		t.Fatal(err)
	}
	previous := active
	active = buildCatalog(raw)
	t.Cleanup(func() { active = previous })
	if p := Resolve(" MIMO-test "); p.PriceMode != model.PriceAuto || p.PriceSource != "xiaomi" || p.CacheRead != 0.1 {
		t.Fatal(p)
	}
	for _, name := range []string{"empty-test", "bad-test", "cache-test", "deepseek-test", "mimo-test-fast"} {
		if GetLLMPrice(name) != nil {
			t.Errorf("unexpected automatic match for %s", name)
		}
	}
	if CandidateCount("empty-test")+CandidateCount("cache-test")+CandidateCount("bad-test") != 0 {
		t.Fatal("invalid offers listed")
	}
	opts, err := Choices(context.Background(), "DeepSeek-Test")
	if err != nil || opts.Preset != nil || len(opts.Providers) != 2 || opts.Providers[0].PriceSource != "alibaba" {
		t.Fatal("wrong offers", err)
	}
	q := opts.Providers[0]
	if got, err := Prepare(q); err != nil || got != q {
		t.Fatal(got, err)
	}
	q.Input++
	for _, bad := range []model.LLMInfo{
		q,
		{Name: "deepseek-test", PriceMode: model.PriceAuto},
		{Name: "empty-test", PriceMode: model.PriceManual},
		{Name: "bad", LLMPrice: model.LLMPrice{Input: math.Inf(1)}},
		{Name: "bad", LLMPrice: model.LLMPrice{Input: 1, Output: -1}},
		{Name: "mimo-test", PriceMode: model.PriceAlias, PriceSource: "MIMO-TEST"},
	} {
		if _, err := Prepare(bad); err == nil {
			t.Errorf("accepted invalid choice %+v", bad)
		}
	}
}

func TestPricesSurviveSyncAndTrackLinks(t *testing.T) {
	ctx := context.Background()
	if err := db.InitDB("sqlite", filepath.Join(t.TempDir(), "prices.db"), false); err != nil {
		t.Fatal(err)
	}
	rows := []model.LLMInfo{
		{Name: "gpt-4o"},
		{Name: "gpt-4o-mini", LLMPrice: model.LLMPrice{Input: 12}},
		{Name: "gpt-4", PriceMode: model.PriceFree},
		{Name: "gpt-4.1-mini", PriceMode: model.PriceManual, LLMPrice: model.LLMPrice{Output: 6}},
		{Name: "gpt-4.1-nano", PriceMode: model.PriceProvider, PriceSource: "example", LLMPrice: model.LLMPrice{Input: 7}},
		{Name: "unpriced-test"},
	}
	names := []string{"gpt-4-turbo"}
	for _, row := range rows {
		names = append(names, row.Name)
	}
	t.Cleanup(func() { _ = op.LLMBatchDelete(names, ctx); _ = db.Close() })
	if err := op.LLMBatchCreate(rows, ctx); err != nil {
		t.Fatal(err)
	}
	if p := Resolve("gpt-4o"); p.PriceMode != model.PriceAuto || p.Input <= 0 {
		t.Fatal(p)
	}
	if p := Resolve("gpt-4o-mini"); p.PriceMode != model.PriceExisting || p.Input != 12 {
		t.Fatal(p)
	}
	if p := GetLLMPrice("gpt-4"); p == nil || *p != (model.LLMPrice{}) {
		t.Fatal("free must override preset")
	}
	if p := GetLLMPrice("unpriced-test"); p != nil {
		t.Fatal("unpriced must remain distinct from free")
	}
	if a := SuggestAlias("Org/GPT-4O-MINI-thinking"); a != "gpt-4o-mini" {
		t.Fatal(a)
	}
	link, err := Prepare(model.LLMInfo{Name: "gpt-4-turbo", PriceMode: model.PriceAlias, PriceSource: "GPT-4o-mini"})
	if err != nil {
		t.Fatal(err)
	}
	if err := op.LLMCreate(link, ctx); err != nil {
		t.Fatal(err)
	}
	if err := op.FillMissingPrices(ctx, active.presets); err != nil {
		t.Fatal(err)
	}
	if err := op.DeleteUnpricedModels(names, ctx); err != nil {
		t.Fatal(err)
	}
	if _, ok := op.LLMInfoGet("unpriced-test"); ok {
		t.Fatal("orphan placeholder survived cleanup")
	}
	for _, name := range names[:len(names)-1] {
		var stored model.LLMInfo
		if err := db.GetDB().Where("name = ?", name).First(&stored).Error; err != nil {
			t.Fatal(err)
		}
		if cached, ok := op.LLMInfoGet(name); !ok || stored != cached {
			t.Fatal(stored, cached)
		}
		if name == "gpt-4o" && stored != active.presets[name] {
			t.Fatal("automatic price not persisted", stored)
		}
	}
	for _, before := range rows[1:5] {
		if after, _ := op.LLMInfoGet(before.Name); after != before {
			t.Fatal("overwrote existing price", after)
		}
	}
	if resolved := Resolve(link.Name); resolved.PriceMode != model.PriceAlias || resolved.Input != 12 {
		t.Fatal(resolved)
	}
	if _, err := Prepare(model.LLMInfo{Name: "other", PriceMode: model.PriceAlias, PriceSource: link.Name}); err == nil {
		t.Fatal("alias chain accepted")
	}
	if err := op.LLMUpdate(model.LLMInfo{Name: link.PriceSource, PriceMode: model.PriceAlias, PriceSource: "gpt-4o"}, ctx); err == nil {
		t.Fatal("reverse alias chain accepted")
	}
	target := rows[1]
	target.Input = 9
	if err := op.LLMUpdate(target, ctx); err != nil {
		t.Fatal(err)
	}
	if p := Resolve(link.Name); p.Input != 9 {
		t.Fatal(p)
	}
	target, err = Prepare(model.LLMInfo{Name: target.Name, PriceMode: model.PriceFree, LLMPrice: target.LLMPrice})
	if err != nil {
		t.Fatal(err)
	}
	if err := op.LLMUpdate(target, ctx); err != nil {
		t.Fatal(err)
	}
	if p := Resolve(link.Name); p.PriceMode != model.PriceMissing || p.PriceSource != target.Name || p.Input != 0 {
		t.Fatal("broken link fell back to preset", p)
	}
}
