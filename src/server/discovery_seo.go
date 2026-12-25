package server

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/apimgr/citylist/src/common/i18n"
)

type sitemapDocument struct {
	XMLName    xml.Name       `xml:"urlset"`
	XMLNS      string         `xml:"xmlns,attr"`
	XMLNSImage string         `xml:"xmlns:image,attr,omitempty"`
	URLs       []sitemapEntry `xml:"url"`
}

type sitemapIndexDocument struct {
	XMLName xml.Name      `xml:"sitemapindex"`
	XMLNS   string        `xml:"xmlns,attr"`
	Files   []sitemapFile `xml:"sitemap"`
}

type sitemapFile struct {
	Location string `xml:"loc"`
}

type sitemapEntry struct {
	Location   string         `xml:"loc"`
	ChangeFreq string         `xml:"changefreq"`
	Priority   string         `xml:"priority"`
	Images     []sitemapImage `xml:"image:image,omitempty"`
}

type sitemapImage struct {
	Location string `xml:"image:loc"`
}

func isSitemapChildPath(path string) bool {
	const prefix = "/sitemap-"
	const suffix = ".xml"
	if !strings.HasPrefix(path, prefix) || !strings.HasSuffix(path, suffix) {
		return false
	}
	number := strings.TrimSuffix(strings.TrimPrefix(path, prefix), suffix)
	if number == "" || number[0] == '0' {
		return false
	}
	for _, digit := range number {
		if digit < '0' || digit > '9' {
			return false
		}
	}
	return true
}

func (s *Server) sitemapChildMethodMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if isSitemapChildPath(r.URL.Path) && r.Method != http.MethodGet {
			w.Header().Set("Allow", http.MethodGet+", "+http.MethodHead)
			s.renderError(w, r, http.StatusMethodNotAllowed, i18n.Translate(i18n.LangFromRequest(r), "errors.method_not_allowed"))
			return
		}
		next.ServeHTTP(w, r)
	})
}

type atomFeed struct {
	XMLName xml.Name   `xml:"feed"`
	XMLNS   string     `xml:"xmlns,attr"`
	ID      string     `xml:"id"`
	Title   string     `xml:"title"`
	Updated string     `xml:"updated"`
	Links   []atomLink `xml:"link"`
}

type atomLink struct {
	Rel  string `xml:"rel,attr,omitempty"`
	Href string `xml:"href,attr"`
}

type rssDocument struct {
	XMLName xml.Name   `xml:"rss"`
	Version string     `xml:"version,attr"`
	Channel rssChannel `xml:"channel"`
}

type rssChannel struct {
	Title string `xml:"title"`
	Link  string `xml:"link"`
	Desc  string `xml:"description"`
}

func (s *Server) handleSitemap(w http.ResponseWriter, r *http.Request) {
	entries := s.sitemapEntries(r)
	limit := s.cfg.Server.SEO.Sitemap.MaxURLs
	if len(entries) > limit {
		index := sitemapIndexDocument{XMLNS: "http://www.sitemaps.org/schemas/sitemap/0.9"}
		files := (len(entries) + limit - 1) / limit
		for number := 1; number <= files; number++ {
			index.Files = append(index.Files, sitemapFile{Location: s.BuildURL(r, "/sitemap-"+strconv.Itoa(number)+".xml")})
		}
		body, err := xml.Marshal(index)
		if err != nil {
			s.renderError(w, r, http.StatusInternalServerError, "")
			return
		}
		s.respondDiscoveryXML(w, r, append([]byte(xml.Header), body...), "application/xml; charset=utf-8")
		return
	}
	s.respondSitemapEntries(w, r, entries)
}

func (s *Server) handleSitemapChild(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		s.renderError(w, r, http.StatusNotFound, i18n.Translate(i18n.LangFromRequest(r), "errors.not_found"))
		return
	}
	part := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/sitemap-"), ".xml")
	number, err := strconv.Atoi(part)
	if err != nil || number < 1 {
		s.renderError(w, r, http.StatusNotFound, i18n.Translate(i18n.LangFromRequest(r), "errors.not_found"))
		return
	}
	entries := s.sitemapEntries(r)
	limit := s.cfg.Server.SEO.Sitemap.MaxURLs
	start := (number - 1) * limit
	if start >= len(entries) || len(entries) <= limit {
		s.renderError(w, r, http.StatusNotFound, i18n.Translate(i18n.LangFromRequest(r), "errors.not_found"))
		return
	}
	end := start + limit
	if end > len(entries) {
		end = len(entries)
	}
	s.respondSitemapEntries(w, r, entries[start:end])
}

func (s *Server) sitemapEntries(r *http.Request) []sitemapEntry {
	document := sitemapDocument{XMLNS: "http://www.sitemaps.org/schemas/sitemap/0.9"}
	if s.cfg.Server.SEO.Sitemap.IncludeImages {
		if imageURL := s.imageURL("og-image", r); imageURL != "" {
			document.XMLNSImage = "http://www.google.com/schemas/sitemap-image/1.1"
		}
	}
	for _, page := range serverPageRegistry {
		if !page.Sitemap || !s.robotsAllowsPath(page.Path) {
			continue
		}
		entry := sitemapEntry{
			Location: s.BuildURL(r, page.Path), ChangeFreq: page.ChangeFreq, Priority: page.Priority,
		}
		if document.XMLNSImage != "" {
			entry.Images = []sitemapImage{{Location: s.imageURL("og-image", r)}}
		}
		document.URLs = append(document.URLs, entry)
	}
	return document.URLs
}

func (s *Server) respondSitemapEntries(w http.ResponseWriter, r *http.Request, entries []sitemapEntry) {
	document := sitemapDocument{XMLNS: "http://www.sitemaps.org/schemas/sitemap/0.9", URLs: entries}
	if s.cfg.Server.SEO.Sitemap.IncludeImages && s.imageURL("og-image", r) != "" {
		document.XMLNSImage = "http://www.google.com/schemas/sitemap-image/1.1"
	}
	body, err := xml.Marshal(document)
	if err != nil {
		s.renderError(w, r, http.StatusInternalServerError, "")
		return
	}
	s.respondDiscoveryXML(w, r, append([]byte(xml.Header), body...), "application/xml; charset=utf-8")
}

func (s *Server) handleAtomFeed(w http.ResponseWriter, r *http.Request) {
	base := s.BuildURL(r, "/")
	updated := s.startedAt.UTC().Format(time.RFC3339)
	document := atomFeed{
		XMLNS: "http://www.w3.org/2005/Atom", ID: base,
		Title: s.feedTitle(), Updated: updated,
		Links: []atomLink{{Href: base}, {Rel: "self", Href: s.BuildURL(r, "/feed.xml")}},
	}
	body, err := xml.Marshal(document)
	if err != nil {
		s.renderError(w, r, http.StatusInternalServerError, "")
		return
	}
	s.respondDiscoveryXML(w, r, append([]byte(xml.Header), body...), "application/atom+xml; charset=utf-8")
}

func (s *Server) handleRSSFeed(w http.ResponseWriter, r *http.Request) {
	document := rssDocument{
		Version: "2.0",
		Channel: rssChannel{
			Title: s.feedTitle(), Link: s.BuildURL(r, "/"),
			Desc: s.cfg.Server.Branding.Description,
		},
	}
	body, err := xml.Marshal(document)
	if err != nil {
		s.renderError(w, r, http.StatusInternalServerError, "")
		return
	}
	s.respondDiscoveryXML(w, r, append([]byte(xml.Header), body...), "application/rss+xml; charset=utf-8")
}

func (s *Server) feedTitle() string {
	if title := strings.TrimSpace(s.cfg.Server.SEO.Feed.Title); title != "" {
		return title
	}
	return s.brandTitle()
}

func (s *Server) respondDiscoveryXML(w http.ResponseWriter, r *http.Request, body []byte, contentType string) {
	digest := sha256.Sum256(body)
	etag := `"` + hex.EncodeToString(digest[:]) + `"`
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Cache-Control", "public, max-age=300")
	w.Header().Set("ETag", etag)
	modified := s.startedAt.UTC().Truncate(time.Second)
	w.Header().Set("Last-Modified", modified.Format(http.TimeFormat))
	if match := r.Header.Get("If-None-Match"); match != "" {
		if match == "*" || match == etag {
			w.WriteHeader(http.StatusNotModified)
			return
		}
	}
	if r.Header.Get("If-None-Match") == "" {
		if modifiedSince := r.Header.Get("If-Modified-Since"); modifiedSince != "" {
			if parsed, err := time.Parse(http.TimeFormat, modifiedSince); err == nil && !modified.After(parsed) {
				w.WriteHeader(http.StatusNotModified)
				return
			}
		}
	}
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = w.Write(body)
	}
}

func (s *Server) robotsAllowsPath(requestPath string) bool {
	allowed := true
	bestLength := -1
	for _, pattern := range s.cfg.Web.Robots.Allow {
		if strings.HasPrefix(requestPath, pattern) && len(pattern) > bestLength {
			allowed = true
			bestLength = len(pattern)
		}
	}
	for _, pattern := range s.cfg.Web.Robots.Deny {
		if strings.HasPrefix(requestPath, pattern) && len(pattern) >= bestLength {
			allowed = false
			bestLength = len(pattern)
		}
	}
	return allowed
}
