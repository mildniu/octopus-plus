package op

import (
	"context"
	"fmt"
	"strings"
	"sync"

	"github.com/bestruirui/octopus/internal/db"
	"github.com/bestruirui/octopus/internal/model"
	"github.com/bestruirui/octopus/internal/utils/cache"
)

var llmModelCache = cache.New[string, model.LLMInfo](16)

// Keep writes and the corresponding cache updates in the same order.
var llmWriteMu sync.Mutex

func LLMInfoGet(name string) (model.LLMInfo, bool) {
	return llmModelCache.Get(strings.ToLower(strings.TrimSpace(name)))
}

func LLMList(ctx context.Context) ([]model.LLMInfo, error) {
	models := make([]model.LLMInfo, 0, llmModelCache.Len())
	for _, row := range llmModelCache.GetAll() {
		models = append(models, row)
	}
	return models, nil
}

// Check both directions while writes are serialized. A linked price must
// never become an intermediate hop, including under concurrent edits.
func checkAlias(row model.LLMInfo) error {
	if row.PriceMode != model.PriceAlias {
		return nil
	}
	if target, ok := LLMInfoGet(row.PriceSource); ok && target.PriceMode == model.PriceAlias {
		return fmt.Errorf("cannot link to another alias")
	}
	for _, other := range llmModelCache.GetAll() {
		if other.PriceMode == model.PriceAlias && other.PriceSource == row.Name {
			return fmt.Errorf("model is already the target of a price link")
		}
	}
	return nil
}

func LLMUpdate(model model.LLMInfo, ctx context.Context) error {
	llmWriteMu.Lock()
	defer llmWriteMu.Unlock()
	_, ok := llmModelCache.Get(model.Name)
	if !ok {
		return fmt.Errorf("model not found")
	}
	if err := checkAlias(model); err != nil {
		return err
	}
	if err := db.GetDB().WithContext(ctx).Save(model).Error; err != nil {
		return err
	}
	llmModelCache.Set(model.Name, model)
	return nil
}

func LLMDelete(modelName string, ctx context.Context) error {
	llmWriteMu.Lock()
	defer llmWriteMu.Unlock()
	_, ok := llmModelCache.Get(modelName)
	if !ok {
		return fmt.Errorf("model not found")
	}
	if err := db.GetDB().WithContext(ctx).Delete(&model.LLMInfo{Name: modelName}).Error; err != nil {
		return err
	}
	llmModelCache.Del(modelName)
	return nil
}
func LLMBatchDelete(modelNames []string, ctx context.Context) error {
	return deletePrices(modelNames, ctx, false)
}

func DeleteUnpricedModels(names []string, ctx context.Context) error {
	return deletePrices(names, ctx, true)
}

func deletePrices(modelNames []string, ctx context.Context, onlyUnpriced bool) error {
	llmWriteMu.Lock()
	defer llmWriteMu.Unlock()
	if onlyUnpriced {
		names := make([]string, 0, len(modelNames))
		for _, name := range modelNames {
			if row, ok := LLMInfoGet(name); ok && row.PriceMode == "" && row.LLMPrice == (model.LLMPrice{}) {
				names = append(names, row.Name)
			}
		}
		modelNames = names
	}
	if len(modelNames) == 0 {
		return nil
	}
	if err := db.GetDB().WithContext(ctx).Where("name IN ?", modelNames).Delete(&model.LLMInfo{}).Error; err != nil {
		return err
	}
	llmModelCache.Del(modelNames...)
	return nil
}
func LLMCreate(model model.LLMInfo, ctx context.Context) error {
	llmWriteMu.Lock()
	defer llmWriteMu.Unlock()
	model.Name = strings.ToLower(strings.TrimSpace(model.Name))
	_, ok := llmModelCache.Get(model.Name)
	if ok {
		return fmt.Errorf("model already exists")
	}
	if err := checkAlias(model); err != nil {
		return err
	}
	if err := db.GetDB().WithContext(ctx).Create(&model).Error; err != nil {
		return err
	}
	llmModelCache.Set(model.Name, model)
	return nil
}
func LLMBatchCreate(llmInfos []model.LLMInfo, ctx context.Context) error {
	llmWriteMu.Lock()
	defer llmWriteMu.Unlock()
	if len(llmInfos) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(llmInfos))
	newLLMInfos := make([]model.LLMInfo, 0, len(llmInfos))
	for _, llmInfo := range llmInfos {
		llmInfo.Name = strings.ToLower(strings.TrimSpace(llmInfo.Name))
		if _, ok := seen[llmInfo.Name]; ok {
			continue
		}
		if _, ok := llmModelCache.Get(llmInfo.Name); ok {
			continue
		}
		seen[llmInfo.Name] = struct{}{}
		newLLMInfos = append(newLLMInfos, llmInfo)
	}
	if len(newLLMInfos) == 0 {
		return nil
	}
	if err := db.GetDB().WithContext(ctx).CreateInBatches(&newLLMInfos, 100).Error; err != nil {
		return err
	}
	for _, llmInfo := range newLLMInfos {
		llmModelCache.Set(llmInfo.Name, llmInfo)
	}
	return nil
}
func LLMGet(name string) (model.LLMPrice, error) {
	row, ok := LLMInfoGet(name)
	if !ok {
		return model.LLMPrice{}, fmt.Errorf("model not found")
	}
	return row.LLMPrice, nil
}

func llmRefreshCache(ctx context.Context) error {
	llmWriteMu.Lock()
	defer llmWriteMu.Unlock()
	models := []model.LLMInfo{}
	if err := db.GetDB().WithContext(ctx).Find(&models).Error; err != nil {
		return err
	}
	llmModelCache.Clear()
	for _, model := range models {
		llmModelCache.Set(model.Name, model)
	}
	return nil
}

// FillMissingPrices persists only exact matches. Re-check under the write lock
// because an admin may have changed the price while the catalog downloaded.
func FillMissingPrices(ctx context.Context, rates map[string]model.LLMInfo) error {
	llmWriteMu.Lock()
	defer llmWriteMu.Unlock()
	for name, next := range rates {
		row, ok := LLMInfoGet(name)
		if !ok || row.LLMPrice != (model.LLMPrice{}) || (row.PriceMode != "" && row.PriceMode != model.PriceAuto) || next.LLMPrice == (model.LLMPrice{}) {
			continue
		}
		result := db.GetDB().WithContext(ctx).Model(&model.LLMInfo{}).
			Where("name = ? AND price_mode IN ? AND input=0 AND output=0 AND cache_read=0 AND cache_write=0", row.Name, []string{"", model.PriceAuto}).
			Select("Input", "Output", "CacheRead", "CacheWrite", "PriceMode", "PriceSource").Updates(&next)
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected == 1 {
			llmModelCache.Set(name, next)
		}
	}
	return nil
}
