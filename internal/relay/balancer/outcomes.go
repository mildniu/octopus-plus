package balancer

import (
	"sync"
	"time"

	"github.com/bestruirui/octopus/internal/model"
)

type outcomeKey struct {
	channel int
	model   string
}
type outcome struct {
	failures int
	last     time.Time
}

var outcomeMu sync.Mutex
var outcomes = map[outcomeKey]outcome{}

// Use only final upstream failures. Catalog outages, client cancellations,
// unsupported parameters, and locally rejected requests are not health signals.
func RecordOutcome(channelID int, name string, status model.AttemptStatus, code int) {
	rememberOutcome(model.ChannelAttempt{ChannelID: channelID, ModelName: name, Status: status}, code, time.Now())
}
func rememberOutcome(a model.ChannelAttempt, code int, now time.Time) {
	k := outcomeKey{a.ChannelID, a.ModelName}
	if k.channel == 0 || k.model == "" {
		return
	}
	outcomeMu.Lock()
	defer outcomeMu.Unlock()
	if a.Status == model.AttemptSuccess {
		delete(outcomes, k)
		return
	}
	if a.Status != model.AttemptFailed || (code != 401 && code != 402 && code != 403 && code != 429 && (code < 500 || code > 599)) {
		return
	}
	v := outcomes[k]
	if now.Sub(v.last) > 5*time.Minute {
		v.failures = 0
	}
	v.last = now
	v.failures++
	outcomes[k] = v
	if len(outcomes) > 4096 {
		for key, v := range outcomes {
			if now.Sub(v.last) > 5*time.Minute {
				delete(outcomes, key)
			}
		}
	}
}

func forgetOutcomes(id int) {
	outcomeMu.Lock()
	defer outcomeMu.Unlock()
	for k := range outcomes {
		if k.channel == id {
			delete(outcomes, k)
		}
	}
}

func deprioritizeUnhealthy(items []model.GroupItem, now time.Time) {
	if len(items) < 2 {
		return
	}
	outcomeMu.Lock()
	defer outcomeMu.Unlock()
	if len(outcomes) == 0 {
		return
	}
	var last []model.GroupItem
	n := 0
	for _, item := range items {
		v := outcomes[outcomeKey{item.ChannelID, item.ModelName}]
		if v.failures >= 3 && now.Sub(v.last) < 2*time.Minute {
			last = append(last, item)
			continue
		}
		items[n] = item
		n++
	}
	copy(items[n:], last)
}
