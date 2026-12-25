package server

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/apimgr/citylist/src/cities"
	"github.com/apimgr/citylist/src/zipcodes"
)

func (s *Server) deniedContentIDs(r *http.Request) map[string]struct{} {
	if s == nil || r == nil || len(s.cfg.Server.GeoIP.ContentRestrictions) == 0 {
		return nil
	}
	selectors := []string{}
	if s.isTorHost(r) {
		selectors = append(selectors, "TOR")
	} else {
		address, valid := normalizeAddress(contactClientIP(r))
		if !valid || address.IsPrivate() || address.IsLoopback() || address.IsLinkLocalUnicast() {
			return nil
		}
		country, err := s.geoIPPolicy.country(address)
		if err != nil {
			return nil
		}
		if country == "" {
			selectors = append(selectors, "UNKNOWN")
		} else {
			selectors = append(selectors, strings.ToUpper(country))
		}
	}
	denied := make(map[string]struct{})
	for _, selector := range selectors {
		for _, contentID := range s.cfg.Server.GeoIP.ContentRestrictions[selector] {
			denied[contentID] = struct{}{}
		}
	}
	return denied
}

func contentIDDenied(denied map[string]struct{}, resource, id string) bool {
	if len(denied) == 0 {
		return false
	}
	_, found := denied[resource+":"+id]
	return found
}

func filterCitiesByContentPolicy(records []cities.City, denied map[string]struct{}) []cities.City {
	if len(denied) == 0 {
		return records
	}
	filtered := make([]cities.City, 0, len(records))
	for _, record := range records {
		if !contentIDDenied(denied, "city", strconv.Itoa(record.ID)) {
			filtered = append(filtered, record)
		}
	}
	return filtered
}
func filterCityDistancesByContentPolicy(records []cities.CityWithDistance, denied map[string]struct{}) []cities.CityWithDistance {
	if len(denied) == 0 {
		return records
	}
	filtered := make([]cities.CityWithDistance, 0, len(records))
	for _, record := range records {
		if !contentIDDenied(denied, "city", strconv.Itoa(record.ID)) {
			filtered = append(filtered, record)
		}
	}
	return filtered
}

func filterZipcodesByContentPolicy(records []zipcodes.Record, denied map[string]struct{}) []zipcodes.Record {
	if len(denied) == 0 {
		return records
	}
	filtered := make([]zipcodes.Record, 0, len(records))
	for _, record := range records {
		if !contentIDDenied(denied, "zipcode", record.ZIP) {
			filtered = append(filtered, record)
		}
	}
	return filtered
}

func countDeniedZipcodes(records []zipcodes.Record, denied map[string]struct{}) int {
	count := 0
	for _, record := range records {
		if contentIDDenied(denied, "zipcode", record.ZIP) {
			count++
		}
	}
	return count
}
