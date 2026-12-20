package server

import (
	"fmt"
	"net/http"

	"github.com/apimgr/citylist/src/common/i18n"
)

type homepageAction struct {
	ID      string `json:"id"`
	Label   string `json:"label"`
	URL     string `json:"url"`
	Primary bool   `json:"primary"`
}

type homepageStat struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	Value string `json:"value"`
}

type homepageItem struct {
	ID          string  `json:"id"`
	Label       string  `json:"label"`
	URL         *string `json:"url"`
	Description string  `json:"description"`
}

type homepageCommand struct {
	ID      string `json:"id"`
	Lang    string `json:"lang"`
	Command string `json:"command"`
}

type homepageSection struct {
	ID          string            `json:"id"`
	Title       string            `json:"title"`
	Description string            `json:"description"`
	Items       []homepageItem    `json:"items,omitempty"`
	Commands    []homepageCommand `json:"commands,omitempty"`
}

type homepageResponse struct {
	Title         string            `json:"title"`
	Description   string            `json:"description"`
	Badge         any               `json:"badge"`
	LeadComponent any               `json:"lead_component"`
	Actions       []homepageAction  `json:"actions"`
	Stats         []homepageStat    `json:"stats"`
	Sections      []homepageSection `json:"sections"`
}

func (s *Server) homepageData(r *http.Request) homepageResponse {
	lang := i18n.LangFromRequest(r)
	apiBase := s.BuildURL(r, "/api/"+s.cfg.Server.APIVersion)
	localized := func(key string) string { return i18n.Translate(lang, "homepage."+key) }
	formatted := func(key string, count int) string {
		return i18n.TranslateFormat(lang, "homepage."+key, map[string]string{"count": fmt.Sprint(count)})
	}
	searchURL := "/search"
	docsURL := "/server/docs/swagger"
	coordinateURL := "/coordinates"
	return homepageResponse{
		Title:       localized("title"),
		Description: localized("description"),
		Actions: []homepageAction{
			{ID: "search", Label: localized("actions.search.label"), URL: searchURL, Primary: true},
			{ID: "api_docs", Label: localized("actions.api_docs.label"), URL: docsURL},
		},
		Stats: []homepageStat{
			{ID: "cities", Label: localized("stats.cities.label"), Value: formatted("stats.cities.value", s.citySvc.Count())},
			{ID: "countries", Label: localized("stats.countries.label"), Value: formatted("stats.countries.value", s.citySvc.CountryCount())},
		},
		Sections: []homepageSection{
			{
				ID: "features", Title: localized("sections.features.title"),
				Description: localized("sections.features.description"),
				Items: []homepageItem{
					{ID: "smart_search", Label: localized("sections.features.items.smart_search.label"), URL: &searchURL, Description: localized("sections.features.items.smart_search.description")},
					{ID: "geolocation", Label: localized("sections.features.items.geolocation.label"), URL: &coordinateURL, Description: localized("sections.features.items.geolocation.description")},
					{ID: "rest_api", Label: localized("sections.features.items.rest_api.label"), URL: &docsURL, Description: localized("sections.features.items.rest_api.description")},
				},
			},
			{
				ID: "quick_start", Title: localized("sections.quick_start.title"),
				Description: localized("sections.quick_start.description"),
				Commands: []homepageCommand{
					{ID: "search_cities", Lang: "bash", Command: `curl "` + apiBase + `/cities/search?q=London"`},
					{ID: "find_nearest_city", Lang: "bash", Command: `curl "` + apiBase + `/cities/coordinates?latitude=51.5074&longitude=-0.1278"`},
					{ID: "cities_by_country", Lang: "bash", Command: `curl "` + apiBase + `/cities/country/US"`},
				},
			},
		},
	}
}

func (s *Server) handleHomepageAPI(w http.ResponseWriter, r *http.Request) {
	s.respondSuccess(w, s.homepageData(r), 0)
}
