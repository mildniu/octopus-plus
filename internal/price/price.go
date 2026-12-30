package price

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/bestruirui/octopus/internal/client"
	"github.com/bestruirui/octopus/internal/model"
	"github.com/bestruirui/octopus/internal/op"
	"github.com/bestruirui/octopus/internal/utils/log"
)

const llmPriceUrl = "https://models.dev/api.json"

// Some curated vendors also resell other model families.
var providerFamilies = map[string][]string{
	"openai":     {"gpt-", "o1", "o3", "o4-", "text-embedding-", "codex-"},
	"anthropic":  {"claude-"},
	"google":     {"gemini-", "gemma-", "lyria-", "deep-research-"},
	"deepseek":   {"deepseek-"},
	"xai":        {"grok-"},
	"alibaba":    {"qwen"},
	"zhipuai":    {"glm-"},
	"minimax":    {"minimax-"},
	"moonshotai": {"kimi-", "moonshot-"},
	"v0":         {"v0-"},
	"xiaomi":     {"mimo-"},
}

var lastUpdateTime time.Time

func UpdateLLMPrice(ctx context.Context) error {
	log.Debugf("update LLM price task started")
	startTime := time.Now()
	defer func() {
		log.Debugf("update LLM price task finished, update time: %s", time.Since(startTime))
	}()
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	client, err := client.GetHTTPClientSystemProxy(false)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, llmPriceUrl, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/91.0.4472.124 Safari/537.36")
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("failed to fetch LLM info: %s", resp.Status)
	}
	var raw map[string]catalogProvider
	if err := json.NewDecoder(io.LimitReader(resp.Body, 64<<20)).Decode(&raw); err != nil {
		return fmt.Errorf("failed to parse LLM info: %w", err)
	}
	if len(raw) == 0 {
		return fmt.Errorf("empty model catalog")
	}
	next := buildCatalog(raw)
	if len(next.quotes) == 0 {
		return fmt.Errorf("catalog has no token prices")
	}
	llmPriceLock.Lock()
	active = next
	lastUpdateTime = time.Now()
	llmPriceLock.Unlock()
	return op.FillMissingPrices(ctx, next.presets)
}

type catalogProvider struct {
	Models map[string]struct {
		ID   string         `json:"id"`
		Cost model.LLMPrice `json:"cost"`
	} `json:"models"`
}

type catalog struct {
	presets map[string]model.LLMInfo
	quotes  map[string][]model.LLMInfo
}

var active = buildCatalog(nil)

func key(s string) string { return strings.ToLower(strings.TrimSpace(s)) }

func valid(p model.LLMPrice) bool {
	for _, v := range []float64{p.Input, p.Output, p.CacheRead, p.CacheWrite} {
		if v < 0 || math.IsNaN(v) || math.IsInf(v, 0) {
			return false
		}
	}
	return p != (model.LLMPrice{})
}

// Rebuild the snapshot off-lock. Only the curated provider list may price a
// request automatically. All other offers require a deliberate selection.
func buildCatalog(raw map[string]catalogProvider) catalog {
	c := catalog{presets: map[string]model.LLMInfo{}, quotes: map[string][]model.LLMInfo{}}
	for name, p := range llmPrice {
		if valid(p) {
			c.presets[name] = model.LLMInfo{Name: name, LLMPrice: p, PriceMode: model.PriceAuto, PriceSource: "builtin"}
		}
	}
	for provider, group := range raw {
		for _, item := range group.Models {
			id := key(item.ID)
			if id == "" || !valid(item.Cost) || (item.Cost.Input == 0 && item.Cost.Output == 0) {
				continue
			}
			c.quotes[id] = append(c.quotes[id], model.LLMInfo{Name: id, LLMPrice: item.Cost, PriceMode: model.PriceProvider, PriceSource: provider})
		}
	}
	for id, offers := range c.quotes {
		sort.Slice(offers, func(i, j int) bool { return offers[i].PriceSource < offers[j].PriceSource })
		var match model.LLMInfo
		ambiguous := false
		for _, q := range offers {
			for _, prefix := range providerFamilies[q.PriceSource] {
				if strings.HasPrefix(id, prefix) {
					if match.Name != "" && match.LLMPrice != q.LLMPrice {
						ambiguous = true
					}
					match = q
					break
				}
			}
		}
		if !ambiguous && match.Name != "" {
			match.PriceMode = model.PriceAuto
			c.presets[id] = match
		}
	}
	return c
}

func GetLastUpdateTime() time.Time {
	llmPriceLock.RLock()
	defer llmPriceLock.RUnlock()
	return lastUpdateTime
}

func Preset(name string) (model.LLMInfo, bool) {
	llmPriceLock.RLock()
	defer llmPriceLock.RUnlock()
	entry, ok := active.presets[key(name)]
	return entry, ok
}

func GetPresetPrice(name string) *model.LLMPrice {
	row, ok := Preset(name)
	if !ok {
		return nil
	}
	return &row.LLMPrice
}
