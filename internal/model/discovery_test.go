package model

import "testing"

func TestMaintenanceKeyDiscovery(t *testing.T) {
	m := SiteModel{Source: "api_key", GroupKey: "default", RouteRawPayload: SiteModelRouteMetadata{EnableGroups: []string{"grok"}}.Marshal()}
	a := SiteAccount{CredentialType: SiteCredentialTypeAPIKey, UserGroups: []SiteUserGroup{{GroupKey: "default", ModelSyncStatus: SiteGroupModelSyncStatusSynced, ModelSyncAuthoritative: true}}}
	if !a.AllowsSiteModel(m, SitePlatformNewAPI) {
		t.Fatal("placeholder group mismatch")
	}
	a.CredentialType = SiteCredentialTypeAccessToken
	if a.AllowsSiteModel(m, SitePlatformNewAPI) {
		t.Fatal("managed group bypass")
	}
	a.CredentialType = SiteCredentialTypeAPIKey
	a.UserGroups[0].ModelSyncAuthoritative = false
	if a.AllowsSiteModel(m, SitePlatformNewAPI) {
		t.Fatal("historical evidence bypass")
	}
	m.Source = "sync_fallback"
	a.UserGroups[0].ModelSyncAuthoritative = true
	if a.AllowsSiteModel(m, SitePlatformNewAPI) {
		t.Fatal("public catalog bypass")
	}
}
