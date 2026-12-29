package relay

import (
	"context"
	"strings"

	"github.com/bestruirui/octopus/internal/db"
	"github.com/bestruirui/octopus/internal/model"
	"github.com/bestruirui/octopus/internal/op"
	"github.com/bestruirui/octopus/internal/transformer/outbound"
)

// Only try an inferred Chat channel when the incoming operation cannot be
// converted to Chat and no enabled native route was configured in this group.
// A speculative request must never edit the cached channel or site model.
func lacksNativeResponses(ctx context.Context, group model.Group) bool {
	for _, item := range group.Items {
		ch, err := op.ChannelGet(item.ChannelID, ctx)
		if err == nil && ch.Enabled && ch.Type == outbound.OutboundTypeOpenAIResponse {
			return false
		}
	}
	return true
}

func automaticRoute(ctx context.Context, ch *model.Channel, name string) (string, bool) {
	if !ch.Enabled || db.GetDB() == nil || ctx.Err() != nil {
		return "", false
	}
	// Match the account and base group even when the channel has a protocol suffix.
	// Do not assume that a site with per-protocol paths shares an API root.
	var row struct {
		RouteRawPayload string
		RouteBaseURLs   string `gorm:"column:route_base_urls"`
	}
	q := db.GetDB().WithContext(ctx).Table("site_channel_bindings AS b").
		Select("m.route_raw_payload, s.route_base_urls").
		Joins("JOIN site_user_groups AS g ON g.site_account_id=b.site_account_id AND g.id=b.site_user_group_id").
		Joins("JOIN site_models AS m ON m.site_account_id=b.site_account_id AND m.group_key=g.group_key").
		Joins("JOIN site_accounts AS a ON a.id=b.site_account_id AND a.site_id=b.site_id").
		Joins("JOIN sites AS s ON s.id=b.site_id").
		Where("b.channel_id=? AND m.model_name=? AND m.route_type=? AND m.route_source=?", ch.ID, name, model.SiteModelRouteTypeFromOutboundType(ch.Type), model.SiteModelRouteSourceSyncInferred).
		Where("a.enabled=? AND s.enabled=? AND s.archived=? AND s.platform<>?", true, true, false, model.SitePlatformAPI).
		Where("m.manual_override=? AND m.disabled=? AND g.projection_disabled=? AND g.projection_suspended=?", false, false, false, false).
		Limit(1).Scan(&row)
	if q.Error != nil || q.RowsAffected != 1 {
		return "", false
	}
	switch strings.TrimSpace(row.RouteBaseURLs) {
	case "", "null", "[]":
	default:
		return "", false
	}
	return row.RouteRawPayload, true
}

func nativeCandidate(ctx context.Context, ch *model.Channel, name string) (*model.Channel, bool) {
	if ch.Type == outbound.OutboundTypeOpenAIResponse || !outbound.IsChatChannelType(ch.Type) {
		return ch, false
	}
	raw, ok := automaticRoute(ctx, ch, name)
	if !ok || !canTryNative(raw, ch.Type == outbound.OutboundTypeOpenAIChat) {
		return ch, false
	}
	candidate := *ch
	candidate.Type = outbound.OutboundTypeOpenAIResponse
	return &candidate, true
}

// Some New API sites report just "openai" even for dual-protocol models.
// Treat explicit chat/completions-only declarations conservatively.
func canTryNative(raw string, chat bool) bool {
	if strings.TrimSpace(raw) == "" {
		return chat
	}
	meta, ok := model.ParseSiteModelRouteMetadata(raw)
	if !ok || !meta.RouteSupported {
		return false
	}
	for _, ep := range meta.SupportedEndpointTypes {
		switch strings.ToLower(strings.TrimSpace(ep)) {
		case "response", "responses", "openai/responses", "openai-response", "openai-responses", "openai_response", "openai_responses", "/v1/responses":
			return true
		}
	}
	return chat && (len(meta.SupportedEndpointTypes) == 0 || (len(meta.SupportedEndpointTypes) == 1 && strings.EqualFold(meta.SupportedEndpointTypes[0], "openai")))
}
