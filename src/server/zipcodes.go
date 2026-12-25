package server

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/apimgr/citylist/src/common/i18n"
	"github.com/apimgr/citylist/src/zipcodes"
	"github.com/go-chi/chi/v5"
)

func (s *Server) handleGetZipcode(w http.ResponseWriter, r *http.Request) {
	if s.zipSvc == nil {
		s.respondError(w, http.StatusServiceUnavailable, "MAINTENANCE", i18n.Translate(i18n.LangFromRequest(r), "search.zip_unavailable"))
		return
	}
	zipCode := chi.URLParam(r, "zip")
	if !validUSZIP(zipCode) {
		s.respondError(w, http.StatusBadRequest, "INVALID_ZIP", i18n.Translate(i18n.LangFromRequest(r), "search.zip_error_detail"))
		return
	}
	record, ok := s.zipSvc.Lookup(zipCode)
	if !ok || contentIDDenied(s.deniedContentIDs(r), "zipcode", zipCode) {
		s.respondError(w, http.StatusNotFound, "NOT_FOUND", i18n.Translate(i18n.LangFromRequest(r), "errors.not_found"))
		return
	}
	s.respondSuccess(w, record, 1)
}

func validUSZIP(value string) bool {
	if len(value) != 5 {
		return false
	}
	for _, digit := range value {
		if digit < '0' || digit > '9' {
			return false
		}
	}
	return true
}

func (s *Server) handleSearchZipcodes(w http.ResponseWriter, r *http.Request) {
	if s.zipSvc == nil {
		s.respondError(w, http.StatusServiceUnavailable, "MAINTENANCE", i18n.Translate(i18n.LangFromRequest(r), "search.zip_unavailable"))
		return
	}
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if len(q) < 2 || len(q) > 100 {
		s.respondError(w, http.StatusBadRequest, "INVALID_QUERY", i18n.Translate(i18n.LangFromRequest(r), "search.query_invalid"))
		return
	}
	limit, err := parseBoundedInt(r.URL.Query().Get("limit"), 20, 1, 100)
	if err != nil {
		s.respondError(w, http.StatusBadRequest, "INVALID_LIMIT", i18n.Translate(i18n.LangFromRequest(r), "search.limit_invalid"))
		return
	}
	results := filterZipcodesByContentPolicy(s.zipSvc.Search(q, r.URL.Query().Get("state"), limit), s.deniedContentIDs(r))
	s.respondSuccess(w, results, len(results))
}

func (s *Server) handleGetZipcodesByState(w http.ResponseWriter, r *http.Request) {
	if s.zipSvc == nil {
		s.respondError(w, http.StatusServiceUnavailable, "MAINTENANCE", i18n.Translate(i18n.LangFromRequest(r), "search.zip_unavailable"))
		return
	}
	state := strings.ToUpper(chi.URLParam(r, "state"))
	if len(state) != 2 || state[0] < 'A' || state[0] > 'Z' || state[1] < 'A' || state[1] > 'Z' {
		s.respondError(w, http.StatusBadRequest, "INVALID_STATE", i18n.Translate(i18n.LangFromRequest(r), "errors.bad_request"))
		return
	}
	page, err := parseBoundedInt(r.URL.Query().Get("page"), 1, 1, 100000)
	if err != nil {
		s.respondError(w, http.StatusBadRequest, "INVALID_PAGE", i18n.Translate(i18n.LangFromRequest(r), "errors.bad_request"))
		return
	}
	limit, err := parseBoundedInt(r.URL.Query().Get("limit"), 100, 1, 1000)
	if err != nil {
		s.respondError(w, http.StatusBadRequest, "INVALID_LIMIT", i18n.Translate(i18n.LangFromRequest(r), "errors.bad_request"))
		return
	}
	rows, total := s.zipSvc.ByState(state, page, limit)
	if denied := s.deniedContentIDs(r); len(denied) > 0 {
		rows = filterZipcodesByContentPolicy(rows, denied)
		allCount := total
		for currentPage := 1; (currentPage-1)*1000 < allCount; currentPage++ {
			allRows, _ := s.zipSvc.ByState(state, currentPage, 1000)
			total -= countDeniedZipcodes(allRows, denied)
		}
	}
	s.respondJSON(w, http.StatusOK, map[string]interface{}{"ok": true, "data": rows, "count": len(rows), "total": total})
}

func (s *Server) handleNearbyZipcodes(w http.ResponseWriter, r *http.Request) {
	if s.zipSvc == nil {
		s.respondError(w, http.StatusServiceUnavailable, "MAINTENANCE", i18n.Translate(i18n.LangFromRequest(r), "search.zip_unavailable"))
		return
	}
	lat, errLat := strconv.ParseFloat(r.URL.Query().Get("lat"), 64)
	lon, errLon := strconv.ParseFloat(r.URL.Query().Get("lon"), 64)
	radius, errRadius := strconv.ParseFloat(r.URL.Query().Get("radius_km"), 64)
	limit, errLimit := parseBoundedInt(r.URL.Query().Get("limit"), 10, 1, 100)
	if errLat != nil || errLon != nil || errRadius != nil || errLimit != nil {
		s.respondError(w, http.StatusBadRequest, "INVALID_PARAMETERS", i18n.Translate(i18n.LangFromRequest(r), "errors.bad_request"))
		return
	}
	results, err := s.zipSvc.Nearby(lat, lon, radius, limit)
	if err != nil {
		s.respondError(w, http.StatusBadRequest, "INVALID_PARAMETERS", i18n.Translate(i18n.LangFromRequest(r), "errors.bad_request"))
		return
	}
	filtered := make([]zipcodes.NearbyRecord, 0, len(results))
	denied := s.deniedContentIDs(r)
	for _, result := range results {
		if !contentIDDenied(denied, "zipcode", result.ZIP) {
			filtered = append(filtered, result)
		}
	}
	s.respondSuccess(w, filtered, len(filtered))
}

func parseBoundedInt(raw string, defaultValue, minValue, maxValue int) (int, error) {
	if raw == "" {
		return defaultValue, nil
	}
	value, err := strconv.Atoi(raw)
	if err != nil || value < minValue || value > maxValue {
		return 0, strconv.ErrSyntax
	}
	return value, nil
}
