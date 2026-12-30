package helper

import (
	"context"

	"github.com/bestruirui/octopus/internal/model"
	"github.com/bestruirui/octopus/internal/op"
	"github.com/bestruirui/octopus/internal/price"
)

func LLMPriceAddToDB(modelNames []string, ctx context.Context) error {
	rows := make([]model.LLMInfo, 0, len(modelNames))
	for _, name := range modelNames {
		if name == "" {
			continue
		}
		row := model.LLMInfo{Name: name}
		if match, ok := price.Preset(name); ok {
			row = match
		}
		rows = append(rows, row)
	}
	return op.LLMBatchCreate(rows, ctx)
}

func LLMPriceDeleteFromDBWithNoPrice(modelNames []string, ctx context.Context) error {
	return op.DeleteUnpricedModels(modelNames, ctx)
}

// Explicit rebuild resets legacy and automatic rates, preserving decisions
// made in the pricing editor since price provenance was introduced.
func LLMPriceRebuild(ctx context.Context) (int, error) {
	llmInfos, err := op.LLMList(ctx)
	if err != nil {
		return 0, err
	}
	updated := 0
	for _, llmInfo := range llmInfos {
		if llmInfo.PriceMode != "" && llmInfo.PriceMode != model.PriceAuto {
			continue
		}
		preset, ok := price.Preset(llmInfo.Name)
		if !ok || preset.LLMPrice == llmInfo.LLMPrice {
			continue
		}
		llmInfo = preset
		if err := op.LLMUpdate(llmInfo, ctx); err != nil {
			return updated, err
		}
		updated++
	}
	return updated, nil
}
