package api

import (
	"testing"

	"deck/internal/config"
)

// A test run of a saved tile uses its credentials, but never sends them to another address.
func TestUseStoredCredentialsOnlyForTheSameAddress(t *testing.T) {
	stored := &config.WidgetConfig{Type: "beszel", URL: "http://hub:8090", Username: "${secret:u}", Password: "${secret:p}"}

	same := &config.WidgetConfig{Type: "beszel", URL: "http://hub:8090", Password: "${secret:_preview_key}"}
	useStoredCredentials(same, stored)
	if same.Username != "${secret:u}" || same.Password != "${secret:_preview_key}" {
		t.Fatalf("blank fields should be filled and typed ones kept: %+v", same)
	}

	other := &config.WidgetConfig{Type: "beszel", URL: "http://hub"}
	useStoredCredentials(other, stored)
	if other.Username != "" || other.Password != "" {
		t.Fatalf("credentials followed a changed address: %+v", other)
	}
}
