package server

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/apimgr/citylist/src/common/i18n"
)

func TestHomepageAPIUsesCanonicalDataContract(t *testing.T) {
	response := doRequest(t, testServer(t), http.MethodGet, "/api/v1/homepage", nil)
	if response.Code != http.StatusOK {
		t.Fatalf("homepage status = %d, want %d", response.Code, http.StatusOK)
	}
	var payload struct {
		OK   bool            `json:"ok"`
		Data json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode homepage response: %v", err)
	}
	if !payload.OK {
		t.Fatal("homepage response is not successful")
	}
	var data map[string]json.RawMessage
	if err := json.Unmarshal(payload.Data, &data); err != nil {
		t.Fatalf("decode homepage data: %v", err)
	}
	wantKeys := []string{"title", "description", "badge", "lead_component", "actions", "stats", "sections"}
	if len(data) != len(wantKeys) {
		t.Fatalf("homepage data has %d fields, want %d: %v", len(data), len(wantKeys), data)
	}
	for _, key := range wantKeys {
		if _, ok := data[key]; !ok {
			t.Errorf("homepage data is missing %q", key)
		}
	}
	var title, description string
	if err := json.Unmarshal(data["title"], &title); err != nil || title != i18n.Translate("en", "homepage.title") {
		t.Errorf("homepage title = %q, want localized homepage title", title)
	}
	if err := json.Unmarshal(data["description"], &description); err != nil || description != i18n.Translate("en", "homepage.description") {
		t.Errorf("homepage description = %q, want localized homepage description", description)
	}
	for key, want := range map[string]int{"actions": 2, "stats": 2, "sections": 2} {
		var items []json.RawMessage
		if err := json.Unmarshal(data[key], &items); err != nil || len(items) != want {
			t.Errorf("homepage %s has %d items, want %d", key, len(items), want)
		}
	}
}
