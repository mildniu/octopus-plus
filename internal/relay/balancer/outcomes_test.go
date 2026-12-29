package balancer

import (
	"github.com/bestruirui/octopus/internal/model"
	"testing"
	"time"
)

func TestMaintenanceOutcomes(t *testing.T) {
	const id = 724991
	a := model.ChannelAttempt{ChannelID: id, ModelName: "a", Status: model.AttemptFailed}
	now := time.Now()
	defer forgetOutcomes(id)
	first := func(name string, at time.Time) int {
		items := []model.GroupItem{{ChannelID: id, ModelName: name}, {ChannelID: 2, ModelName: name}}
		deprioritizeUnhealthy(items, at)
		if items[0].ChannelID == items[1].ChannelID {
			t.Fatal("candidate lost")
		}
		return items[0].ChannelID
	}
	for _, code := range []int{0, 400, 401, 401} {
		rememberOutcome(a, code, now)
	}
	if first("a", now) != id {
		t.Fatal("false positive")
	}
	rememberOutcome(a, 401, now)
	if first("a", now) != 2 || first("b", now) != id || first("a", now.Add(3*time.Minute)) != id {
		t.Fatal("bad suppression scope")
	}
	a.Status = model.AttemptSuccess
	rememberOutcome(a, 200, now)
	if first("a", now) != id {
		t.Fatal("not reset")
	}
}
