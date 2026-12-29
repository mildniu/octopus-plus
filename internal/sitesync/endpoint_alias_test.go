package sitesync

import (
	"github.com/bestruirui/octopus/internal/model"
	"testing"
)

func TestResponseEndpointAliases(t *testing.T) {
	for _, s := range []string{"openai-response", "openai-responses", "openai_response", "openai_responses", "OPENAI-RESPONSE"} {
		d, ok := buildSiteModelRouteDetection("gpt-6.2-sol", nil, []string{"openai", s}, "/api/pricing", nil)
		if !ok || d.RouteType != model.SiteModelRouteTypeOpenAIResponse {
			t.Fatalf("did not recognize %q", s)
		}
	}
	if _, ok := mapSupportedEndpointType("openai-response-compact"); ok {
		t.Fatal("compact-only must not imply responses")
	}
}
