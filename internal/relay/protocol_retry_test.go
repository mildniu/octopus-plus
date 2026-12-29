package relay

import (
	"net/http"
	"strings"
	"testing"

	"github.com/bestruirui/octopus/internal/db"
	"github.com/bestruirui/octopus/internal/model"
	"github.com/bestruirui/octopus/internal/op"
	wire "github.com/bestruirui/octopus/internal/transformer/model"
	"github.com/bestruirui/octopus/internal/transformer/outbound"
)

func TestEndpointRejectionScope(t *testing.T) {
	for _, tc := range []struct {
		status        int
		code, message string
		want          bool
	}{
		{400, "unsupported_endpoint", "", true},
		{400, "", "use /v1/responses instead", true},
		{404, "", "404 page not found", true},
		{404, "model_not_found", "model not found", false},
		{400, "invalid_request_error", "missing tool result", false},
		{400, "unknown_parameter", "unsupported endpoint", false},
		{401, "unsupported_endpoint", "", false},
		{403, "unsupported_endpoint", "", false},
		{429, "unsupported_endpoint", "", false},
		{500, "unsupported_endpoint", "", false},
		{503, "unsupported_endpoint", "", false},
	} {
		if got := rejectedProtocol(tc.status, protocolError{Code: tc.code, Message: tc.message}); got != tc.want {
			t.Errorf("case %+v returned %v", tc, got)
		}
	}
}

func TestProtocolChoice(t *testing.T) {
	for _, tc := range []struct {
		from   outbound.OutboundType
		format wire.APIFormat
		hint   string
		want   outbound.OutboundType
	}{
		{outbound.OutboundTypeOpenAIChat, wire.APIFormatOpenAIResponse, "", outbound.OutboundTypeOpenAIResponse},
		{outbound.OutboundTypeOpenAIResponse, wire.APIFormatOpenAIChatCompletion, "", outbound.OutboundTypeOpenAIChat},
		{outbound.OutboundTypeGemini, wire.APIFormatAnthropicMessage, "", outbound.OutboundTypeAnthropic},
		{outbound.OutboundTypeVolcengine, wire.APIFormatOpenAIChatCompletion, "", outbound.OutboundTypeOpenAIChat},
		{outbound.OutboundTypeAnthropic, wire.APIFormatOpenAIChatCompletion, "use /v1/responses instead", outbound.OutboundTypeOpenAIResponse},
	} {
		if got, ok := otherProtocol(tc.from, tc.format, "", tc.hint); !ok || got != tc.want {
			t.Errorf("case %+v returned %d", tc, got)
		}
	}
}

func TestRemoveGeneratedReferences(t *testing.T) {
	body := `{"input":[{"type":"item_reference","id":"msg_a"},{"type":"function_call_output","call_id":"call_1","item_reference":"auto","output":"OK"}],"metadata":{"large":9007199254740993}}`
	req, _ := http.NewRequest("POST", "https://example.invalid", strings.NewReader(body))
	for _, idx := range []int{-1, 0, 5} {
		if _, ok := removeGeneratedReferences(req, idx); ok {
			t.Fatal("removed wrong field")
		}
	}
	b, ok := removeGeneratedReferences(req, 1)
	if !ok || strings.Contains(string(b), "auto") || !strings.Contains(string(b), "call_1") || !strings.Contains(string(b), "9007199254740993") || !strings.Contains(string(b), "msg_a") {
		t.Fatalf("wrong result: %s", b)
	}
}

func TestAutoNativeResponsesWSAndHTTP(t *testing.T) {
	env := newWSIngressEnv(t, func(n int, body []byte, w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/responses" || !strings.Contains(string(body), `"namespace"`) {
			t.Errorf("native tool was not preserved: %s", r.URL.Path)
		}
		wsIngressStatelessUpstream(n, body, w, r)
	})
	chat := outbound.OutboundTypeOpenAIChat
	if _, err := op.ChannelUpdate(&model.ChannelUpdateRequest{ID: env.channel.ID, Type: &chat}, env.ctx); err != nil {
		t.Fatal(err)
	}
	dbx := db.GetDB()
	site := model.Site{Name: "test", Platform: model.SitePlatformNewAPI, Enabled: true, BaseURL: env.baseURL}
	if err := dbx.Create(&site).Error; err != nil {
		t.Fatal(err)
	}
	account := model.SiteAccount{SiteID: site.ID, Enabled: true, Name: "test", CredentialType: model.SiteCredentialTypeAPIKey}
	if err := dbx.Create(&account).Error; err != nil {
		t.Fatal(err)
	}
	group := model.SiteUserGroup{SiteAccountID: account.ID, GroupKey: "default", ModelSyncStatus: model.SiteGroupModelSyncStatusSynced}
	if err := dbx.Create(&group).Error; err != nil {
		t.Fatal(err)
	}
	m := model.SiteModel{SiteAccountID: account.ID, GroupKey: "default", ModelName: "gpt-4o", RouteSource: model.SiteModelRouteSourceSyncInferred, RouteType: model.SiteModelRouteTypeOpenAIChat}
	if err := dbx.Create(&m).Error; err != nil {
		t.Fatal(err)
	}
	binding := model.SiteChannelBinding{SiteID: site.ID, SiteAccountID: account.ID, SiteUserGroupID: &group.ID, GroupKey: "default", ChannelID: env.channel.ID}
	if err := dbx.Create(&binding).Error; err != nil {
		t.Fatal(err)
	}
	const tools = `"tools":[{"type":"namespace","name":"coding","tools":[]}],`
	env.mustComplete(wsIngressCreate(tools, wsIngressUserItem("hello")))
	response := env.post(wsIngressCreate(tools+`"stream":true,`, wsIngressUserItem("second")))
	if response.Code != 200 || !strings.Contains(response.Body.String(), "response.completed") {
		t.Fatal(response.Body.String())
	}
	ch, err := op.ChannelGet(env.channel.ID, env.ctx)
	if err != nil || ch.Type != chat || env.upstreamRequestCount() != 2 {
		t.Fatal("unexpected persistent change or call count")
	}
	if err := dbx.Model(&m).Update("manual_override", true).Error; err != nil {
		t.Fatal(err)
	}
	if _, ok := nativeCandidate(env.ctx, ch, "gpt-4o"); ok {
		t.Fatal("manual override ignored")
	}
}
