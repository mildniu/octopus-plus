package price

import (
	"context"
	"errors"
	"sort"
	"strings"

	"github.com/bestruirui/octopus/internal/model"
	"github.com/bestruirui/octopus/internal/op"
)

// A zero placeholder has no authority over a real price. Only an explicit
// free decision means zero. A broken mapping is visible as unpriced.
func Resolve(name string) model.LLMInfo {
	name = key(name)
	row, ok := op.LLMInfoGet(name)
	if ok && row.PriceMode == model.PriceAlias {
		target := direct(key(row.PriceSource))
		if valid(target.LLMPrice) {
			row.LLMPrice = target.LLMPrice
			return row
		}
		return model.LLMInfo{Name: name, PriceMode: model.PriceMissing, PriceSource: row.PriceSource}
	}
	return resolveDirect(name, row)
}

func direct(name string) model.LLMInfo {
	row, _ := op.LLMInfoGet(name)
	return resolveDirect(name, row)
}

func resolveDirect(name string, row model.LLMInfo) model.LLMInfo {
	if row.Name != "" {
		switch row.PriceMode {
		case model.PriceFree:
			row.LLMPrice = model.LLMPrice{}
			return row
		case model.PriceAlias:
			return model.LLMInfo{Name: name, PriceMode: model.PriceMissing}
		}
		if valid(row.LLMPrice) {
			if row.PriceMode == "" {
				row.PriceMode = model.PriceExisting
			}
			return row
		}
	}
	if p, ok := Preset(name); ok {
		return p
	}
	return model.LLMInfo{Name: name, PriceMode: model.PriceMissing}
}

func GetLLMPrice(name string) *model.LLMPrice {
	row := Resolve(name)
	if row.PriceMode == model.PriceMissing {
		return nil
	}
	return &row.LLMPrice
}

type Options struct {
	Aliases   []model.LLMInfo `json:"aliases"`
	Providers []model.LLMInfo `json:"providers"`
	Preset    *model.LLMInfo  `json:"preset,omitempty"`
}

func optionsSnapshot() catalog {
	llmPriceLock.RLock()
	defer llmPriceLock.RUnlock()
	return active
}

// Suggest the most specific priced base without scanning the full catalog.
func SuggestAlias(name string) string {
	name = key(name)
	_, short, _ := strings.Cut(name, "/")
	longest := ""
	for _, base := range []string{name, short} {
		for len(base) > len(longest) {
			if base != name && valid(direct(base).LLMPrice) {
				longest = base
				break
			}
			i := strings.LastIndexByte(base, '-')
			if i <= 0 {
				break
			}
			base = base[:i]
		}
	}
	return longest
}

// Show close names first, but never use fuzzy matching to charge a request.
func similar(name, base string) bool {
	_, short, ok := strings.Cut(name, "/")
	return strings.HasPrefix(name, base+"-") || (ok && (short == base || strings.HasPrefix(short, base+"-")))
}

func Choices(ctx context.Context, name string) (Options, error) {
	name = key(name)
	c := optionsSnapshot()
	opts := Options{Aliases: []model.LLMInfo{}, Providers: []model.LLMInfo{}}
	if p, ok := c.presets[name]; ok {
		opts.Preset = &p
	}
	for _, q := range c.quotes[name] {
		if opts.Preset == nil || q.PriceSource != opts.Preset.PriceSource {
			opts.Providers = append(opts.Providers, q)
		}
	}
	rows, err := op.LLMList(ctx)
	if err != nil {
		return opts, err
	}
	names := map[string]bool{}
	for _, r := range rows {
		names[r.Name] = true
	}
	for k := range c.presets {
		names[k] = true
	}
	for k := range names {
		if k == name {
			continue
		}
		if p := direct(k); valid(p.LLMPrice) {
			opts.Aliases = append(opts.Aliases, p)
		}
	}
	sort.Slice(opts.Aliases, func(i, j int) bool {
		a, b := opts.Aliases[i].Name, opts.Aliases[j].Name
		sa, sb := similar(name, a), similar(name, b)
		if sa != sb {
			return sa
		}
		if sa && len(a) != len(b) {
			return len(a) > len(b)
		}
		return a < b
	})
	return opts, nil
}

// Validate the selected offer again at save time. The client cannot supply a
// different rate under a provider's name or create an alias chain.
func Prepare(row model.LLMInfo) (model.LLMInfo, error) {
	row.Name = key(row.Name)
	invalid := errors.New("invalid price or source")
	if row.Name == "" || len(row.PriceSource) > 512 {
		return row, invalid
	}
	switch row.PriceMode {
	case "", model.PriceManual:
		row.PriceSource = ""
		if row.PriceMode == "" && row.LLMPrice == (model.LLMPrice{}) {
			return row, nil
		}
		if !valid(row.LLMPrice) {
			return row, invalid
		}
		row.PriceMode = model.PriceManual
	case model.PriceFree:
		row.PriceSource = ""
		row.LLMPrice = model.LLMPrice{}
	case model.PriceAuto:
		if preset, ok := Preset(row.Name); ok {
			return preset, nil
		}
		return row, invalid
	case model.PriceAlias:
		row.PriceSource = key(row.PriceSource)
		if row.Name == row.PriceSource || row.PriceSource == "" || !valid(direct(row.PriceSource).LLMPrice) {
			return row, invalid
		}
		row.LLMPrice = model.LLMPrice{}
	case model.PriceProvider:
		for _, q := range optionsSnapshot().quotes[row.Name] {
			if q.PriceSource == row.PriceSource && row.LLMPrice == q.LLMPrice {
				return q, nil
			}
		}
		return row, invalid
	default:
		return row, invalid
	}
	return row, nil
}

// CandidateCount counts same-ID offers, not inferred aliases.
func CandidateCount(name string) int {
	return len(optionsSnapshot().quotes[key(name)])
}
