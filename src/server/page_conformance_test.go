package server

import (
	"bytes"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/apimgr/citylist/src/config"
	htmlparser "golang.org/x/net/html"
)

func TestRegisteredPagesAndErrorsConformToHTMLRequirements(t *testing.T) {
	s := testServer(t)
	paths := make([]string, 0, len(serverPageRegistry)+3)
	for _, page := range serverPageRegistry {
		paths = append(paths, page.Path)
	}
	paths = append(paths, "/server/preferences", "/server/contact", "/server/healthz")
	resolvedLinks := make(map[string]int)
	for _, path := range paths {
		t.Run(path, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, path, nil)
			req.Header.Set("Accept", "text/html")
			rec := httptest.NewRecorder()
			s.Router().ServeHTTP(rec, req)
			if rec.Code != http.StatusOK || !strings.Contains(rec.Header().Get("Content-Type"), "text/html") {
				t.Fatalf("GET %s = %d %q, want HTML 200", path, rec.Code, rec.Header().Get("Content-Type"))
			}
			assertPageConformance(t, rec.Body.Bytes(), path, func(link string) int {
				linkURL, err := url.Parse(link)
				if err != nil {
					return http.StatusBadRequest
				}
				if linkURL.IsAbs() && linkURL.Host != "example.com" {
					return http.StatusOK
				}
				linkPath := linkURL.Path
				if linkPath == "" {
					linkPath = path
				}
				requestPath := linkPath
				if linkURL.RawQuery != "" {
					requestPath += "?" + linkURL.RawQuery
				}
				if status, ok := resolvedLinks[requestPath]; ok {
					return status
				}
				request := httptest.NewRequest(http.MethodGet, requestPath, nil)
				request.Header.Set("Accept", "text/html")
				response := httptest.NewRecorder()
				s.Router().ServeHTTP(response, request)
				resolvedLinks[requestPath] = response.Code
				return response.Code
			})
			assertRegisteredHubLinks(t, rec.Body.Bytes(), path)
		})
	}

	for _, page := range serverPageRegistry {
		if page.Hub == "" {
			continue
		}
		if strings.Count(page.Path, "/") != strings.Count("/server/"+page.Hub, "/")+1 {
			t.Errorf("registered page %s is not a direct child of its %s hub", page.Path, page.Hub)
		}
	}

	for _, status := range []int{
		http.StatusBadRequest, http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound,
		http.StatusInternalServerError, http.StatusBadGateway, http.StatusServiceUnavailable,
	} {
		t.Run(fmt.Sprintf("error_%d", status), func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/error-test", nil)
			req.Header.Set("Accept", "text/html")
			rec := httptest.NewRecorder()
			s.renderError(rec, req, status, "private error details")
			assertPageConformance(t, rec.Body.Bytes(), "/error-test", nil)
		})
	}
}

func assertRegisteredHubLinks(t *testing.T, body []byte, path string) {
	t.Helper()
	var hub string
	switch path {
	case "/server/preferences":
		hub = "preferences"
	case "/server/help":
		hub = "help"
	default:
		return
	}
	doc, err := htmlparser.Parse(bytes.NewReader(body))
	if err != nil {
		t.Fatalf("parse hub %s: %v", path, err)
	}
	want := make(map[string]int)
	for _, page := range serverPageRegistry {
		if page.Hub == hub {
			want[page.Path]++
		}
	}
	got := make(map[string]int)
	walkHTML(doc, func(node *htmlparser.Node) {
		if node.Type == htmlparser.ElementNode && node.Data == "a" && hasAncestorClass(node, "hub-list") {
			got[attrValue(node, "href")]++
		}
	})
	for page, count := range want {
		if got[page] != count {
			t.Errorf("hub %s lists registered page %s %d times; want %d", path, page, got[page], count)
		}
	}
	for page, count := range got {
		if want[page] != count {
			t.Errorf("hub %s lists unregistered or duplicate page %s %d times", path, page, count)
		}
	}
}

func TestPageTemplatesUseSharedShellWithoutDuplicateChrome(t *testing.T) {
	entries, err := templateFS.ReadDir("template/page")
	if err != nil {
		t.Fatalf("read page templates: %v", err)
	}
	classAttributes := regexp.MustCompile(`class="([^"]*)"`)
	forbidden := map[string]bool{
		"header": true, "nav-brand": true, "nav-links": true, "nav-toggle": true,
		"nav-checkbox": true, "nav-panel": true, "nav-overlay": true, "nav-close": true,
		"footer": true, "footer-links": true, "header-actions": true,
	}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".tmpl") {
			continue
		}
		path := "template/page/" + entry.Name()
		contents, err := templateFS.ReadFile(path)
		if err != nil {
			t.Errorf("read %s: %v", path, err)
			continue
		}
		for _, attribute := range classAttributes.FindAllStringSubmatch(string(contents), -1) {
			for _, className := range strings.Fields(attribute[1]) {
				if forbidden[className] {
					t.Errorf("%s duplicates shared shell class %q", path, className)
				}
			}
		}
		if strings.Contains(string(contents), "/static/js/app.js") {
			t.Errorf("%s includes the shared application script", path)
		}
	}
}

func TestOperatorHeaderContentIsLastAndPreservesSharedHeader(t *testing.T) {
	baseHeader := renderHeaderForConformance(t, testServer(t))
	cfg := config.DefaultConfig()
	cfg.Server.Branding.Content.Header = config.BrandingPageContent{
		Format: "html",
		Body:   `<span id="conformance-header-fragment">Operator notice</span>`,
	}
	configuredHeader := renderHeaderForConformance(t, testServerWithConfig(t, cfg))
	children := elementChildren(configuredHeader)
	if len(children) != 5 || attrValue(children[4], "id") != "conformance-header-fragment" {
		t.Fatalf("configured header fragment is not the final child: %s", nodeHTML(configuredHeader))
	}
	if len(elementChildren(baseHeader)) != 4 {
		t.Fatalf("base header has unexpected elements: %s", nodeHTML(baseHeader))
	}
	var before, after bytes.Buffer
	for _, child := range elementChildren(baseHeader) {
		clearDynamicCSRF(child)
		if err := htmlparser.Render(&before, child); err != nil {
			t.Fatal(err)
		}
	}
	for _, child := range children[:4] {
		clearDynamicCSRF(child)
		if err := htmlparser.Render(&after, child); err != nil {
			t.Fatal(err)
		}
	}
	if before.String() != after.String() {
		t.Fatalf("adding header content changed shared header markup\nbefore: %s\nafter:  %s", before.String(), after.String())
	}
}

func TestTextBrowserGetsNoJavaScriptHTML(t *testing.T) {
	response := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, "/", nil)
	request.Header.Set("Accept", "text/html")
	request.Header.Set("User-Agent", "Lynx/2.9.0")
	testServer(t).Router().ServeHTTP(response, request)
	if response.Code != http.StatusOK || !strings.Contains(response.Header().Get("Content-Type"), "text/html") {
		t.Fatalf("text browser GET / = %d %q, want HTML 200", response.Code, response.Header().Get("Content-Type"))
	}
	if strings.Contains(strings.ToLower(response.Body.String()), "<script") || strings.Contains(strings.ToLower(response.Body.String()), "<noscript") {
		t.Fatal("text browser response retained script or noscript markup")
	}
	if !strings.Contains(strings.Join(response.Header().Values("Vary"), ","), "User-Agent") {
		t.Fatal("text browser response does not vary by User-Agent")
	}
	variant := renderNoJSHTML([]byte(`<html><body><noscript><a href="/plain">Use the plain page</a></noscript><button type="button">Copy</button><script>window.alert(1)</script><main>Citylist</main></body></html>`))
	if strings.Contains(strings.ToLower(string(variant)), "<script") || strings.Contains(strings.ToLower(string(variant)), "<noscript") || strings.Contains(string(variant), "Copy") {
		t.Fatalf("no-JS transform retained JavaScript-only markup: %s", variant)
	}
	if !strings.Contains(string(variant), `href="/plain"`) || !strings.Contains(string(variant), "Citylist") {
		t.Fatalf("no-JS transform lost server content or fallback link: %s", variant)
	}
}

func TestRenderedPageStoresTranslatedOfflineStrings(t *testing.T) {
	request := httptest.NewRequest(http.MethodGet, "/", nil)
	request.Header.Set("Accept", "text/html")
	response := httptest.NewRecorder()
	testServer(t).Router().ServeHTTP(response, request)
	for _, value := range []string{`id="offline-strings"`, `"title":"Offline"`, `"heading":"You are offline"`, `"reload":"Reload"`} {
		if !strings.Contains(response.Body.String(), value) {
			t.Errorf("rendered page is missing offline string %q", value)
		}
	}
}

func TestSharedShellBannerDrawerAndPreferencesFormOrder(t *testing.T) {
	for _, path := range []string{"/", "/server/preferences"} {
		t.Run(path, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodGet, path, nil)
			request.Header.Set("Accept", "text/html")
			response := httptest.NewRecorder()
			testServer(t).Router().ServeHTTP(response, request)
			doc, err := htmlparser.Parse(bytes.NewReader(response.Body.Bytes()))
			if err != nil {
				t.Fatal(err)
			}
			var body *htmlparser.Node
			walkHTML(doc, func(node *htmlparser.Node) {
				if node.Type == htmlparser.ElementNode && node.Data == "body" {
					body = node
				}
			})
			if body == nil {
				t.Fatal("rendered document has no body")
			}
			children := elementChildren(body)
			indexOf := func(match func(*htmlparser.Node) bool) int {
				for index, child := range children {
					if match(child) {
						return index
					}
				}
				return -1
			}
			headerIndex := indexOf(func(node *htmlparser.Node) bool { return node.Data == "header" && hasClass(node, "site-header") })
			mainIndex := indexOf(func(node *htmlparser.Node) bool { return node.Data == "main" })
			panelIndex := indexOf(func(node *htmlparser.Node) bool { return node.Data == "nav" && hasClass(node, "nav-panel") })
			if headerIndex < 0 || mainIndex < 0 || panelIndex <= mainIndex {
				t.Fatalf("shared chrome order is invalid: header=%d main=%d drawer=%d", headerIndex, mainIndex, panelIndex)
			}
			for _, child := range children {
				if child.Data == "aside" && hasClass(child, "cookie-banner") && indexOf(func(candidate *htmlparser.Node) bool { return candidate == child }) >= headerIndex {
					t.Error("cookie consent banner appears after the header")
				}
			}
			var headerNav, drawer *htmlparser.Node
			navCloseCount := 0
			walkHTML(body, func(node *htmlparser.Node) {
				if node.Type != htmlparser.ElementNode {
					return
				}
				if node.Data == "nav" && hasClass(node, "nav-links") {
					headerNav = node
				}
				if node.Data == "nav" && hasClass(node, "nav-panel") {
					drawer = node
				}
				if node.Data == "label" && hasClass(node, "nav-close") {
					navCloseCount++
				}
			})
			if headerNav == nil || drawer == nil {
				t.Fatal("shared header navigation or mobile drawer is missing")
			}
			headerLinks := elementChildren(headerNav)
			var drawerLinks []*htmlparser.Node
			for _, child := range elementChildren(drawer) {
				if child.Data == "label" && hasClass(child, "nav-close") {
					continue
				}
				if child.Data != "a" {
					t.Errorf("mobile drawer contains unexpected element %q", child.Data)
					continue
				}
				drawerLinks = append(drawerLinks, child)
			}
			if navCloseCount != 1 || len(headerLinks) != len(drawerLinks) {
				t.Fatalf("mobile drawer must contain one close label and the same navigation links: close=%d header=%d drawer=%d", navCloseCount, len(headerLinks), len(drawerLinks))
			}
			for index, headerLink := range headerLinks {
				if headerLink.Data != "a" || attrValue(headerLink, "href") != attrValue(drawerLinks[index], "href") || attrValue(headerLink, "aria-current") != attrValue(drawerLinks[index], "aria-current") {
					t.Errorf("mobile drawer link %d does not match the ordered desktop link: header=%q/%q drawer=%q/%q", index, attrValue(headerLink, "href"), attrValue(headerLink, "aria-current"), attrValue(drawerLinks[index], "href"), attrValue(drawerLinks[index], "aria-current"))
				}
			}
			if path == "/server/preferences" {
				postForms := 0
				for _, node := range nodesIn(body) {
					if node.Type == htmlparser.ElementNode && node.Data == "form" && strings.EqualFold(attrValue(node, "method"), http.MethodPost) {
						postForms++
					}
				}
				if postForms != 1 {
					t.Errorf("preferences page has %d POST forms; want one consolidated form", postForms)
				}
			}
		})
	}
}

func TestFallbackErrorIsMinimalAndLanguageIndependent(t *testing.T) {
	for _, accept := range []string{"text/html", "application/json"} {
		t.Run(accept, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodGet, "/error-test", nil)
			request.Header.Set("Accept", accept)
			request.AddCookie(&http.Cookie{Name: "lang", Value: "fr"})
			response := httptest.NewRecorder()
			writeFallbackError(response, request, http.StatusInternalServerError)
			if response.Code != http.StatusInternalServerError {
				t.Fatalf("fallback status = %d, want 500", response.Code)
			}
			body := response.Body.String()
			if accept == "application/json" {
				if !strings.Contains(body, `"ok":false`) || !strings.Contains(body, `"error":"SERVER_ERROR"`) || !strings.Contains(body, `"message":"Internal Server Error"`) || strings.Contains(body, `"status"`) {
					t.Fatalf("fallback JSON is not the canonical minimal error envelope: %s", body)
				}
				return
			}
			for _, required := range []string{`lang="en"`, "<main>", "<h1>500 Internal Server Error</h1>", `href="/">Home</a>`} {
				if !strings.Contains(body, required) {
					t.Errorf("fallback HTML is missing %q: %s", required, body)
				}
			}
			for _, forbidden := range []string{`lang="fr"`, `<header`, `<footer`, `theme-`} {
				if strings.Contains(body, forbidden) {
					t.Errorf("fallback HTML unexpectedly depends on translated/theme chrome (%q): %s", forbidden, body)
				}
			}
		})
	}
}

func nodesIn(root *htmlparser.Node) []*htmlparser.Node {
	nodes := make([]*htmlparser.Node, 0)
	walkHTML(root, func(node *htmlparser.Node) { nodes = append(nodes, node) })
	return nodes
}

func clearDynamicCSRF(node *htmlparser.Node) {
	walkHTML(node, func(child *htmlparser.Node) {
		if child.Type != htmlparser.ElementNode || child.Data != "input" || attrValue(child, "name") != "csrf_token" {
			return
		}
		for index := range child.Attr {
			if strings.EqualFold(child.Attr[index].Key, "value") {
				child.Attr[index].Val = "[csrf-token]"
			}
		}
	})
}

func renderHeaderForConformance(t *testing.T, s *Server) *htmlparser.Node {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("Accept", "text/html")
	rec := httptest.NewRecorder()
	s.Router().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET / = %d", rec.Code)
	}
	doc, err := htmlparser.Parse(bytes.NewReader(rec.Body.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	var header *htmlparser.Node
	walkHTML(doc, func(node *htmlparser.Node) {
		if node.Type == htmlparser.ElementNode && node.Data == "header" && hasClass(node, "site-header") {
			header = node
		}
	})
	if header == nil {
		t.Fatal("page has no shared header")
	}
	return header
}

func assertPageConformance(t *testing.T, body []byte, path string, resolveLink func(string) int) {
	t.Helper()
	doc, err := htmlparser.Parse(bytes.NewReader(body))
	if err != nil {
		t.Fatalf("parse %s: %v", path, err)
	}
	var nodes []*htmlparser.Node
	walkHTML(doc, func(node *htmlparser.Node) { nodes = append(nodes, node) })
	mainCount, h1Count := 0, 0
	pageTitle := ""
	var mainNode, headerNode *htmlparser.Node
	ids := make(map[string]bool)
	labels := make(map[string]bool)
	controls := make([]*htmlparser.Node, 0)
	for _, node := range nodes {
		if node.Type != htmlparser.ElementNode {
			continue
		}
		switch node.Data {
		case "main":
			mainCount++
			mainNode = node
		case "h1":
			h1Count++
			pageTitle = strings.Join(strings.Fields(nodeText(node)), " ")
		case "h2":
			if title := strings.Join(strings.Fields(nodeText(node)), " "); pageTitle != "" && strings.EqualFold(title, pageTitle) {
				t.Errorf("%s repeats the page title in a card heading", path)
			}
		case "header":
			if hasClass(node, "site-header") {
				headerNode = node
			}
		case "label":
			if id := attrValue(node, "for"); id != "" {
				labels[id] = true
			}
		case "script":
			typeValue := strings.ToLower(attrValue(node, "type"))
			if attrValue(node, "src") == "" && typeValue != "application/ld+json" && typeValue != "application/json" && strings.TrimSpace(nodeText(node)) != "" {
				t.Errorf("%s contains an executable inline script", path)
			}
		case "style":
			t.Errorf("%s contains a style element", path)
		case "img":
			if _, exists := attr(node, "alt"); !exists {
				t.Errorf("%s contains an image without alt", path)
			}
			if hasAncestorClass(node, "nav-brand") && strings.TrimSpace(attrValue(node, "alt")) == "" {
				t.Errorf("%s brand logo has no accessible application name", path)
			}
		case "table":
			if !hasDescendant(node, "thead") {
				t.Errorf("%s contains a table without thead", path)
			}
			if !hasAncestorClass(node, "table-wrapper") {
				t.Errorf("%s contains a table outside .table-wrapper", path)
			}
		case "input", "select", "textarea":
			if node.Data == "input" && strings.EqualFold(attrValue(node, "type"), "hidden") {
				break
			}
			controls = append(controls, node)
		}
		for _, attribute := range node.Attr {
			name := strings.ToLower(attribute.Key)
			if name == "style" {
				t.Errorf("%s contains an inline style attribute", path)
			}
			if strings.HasPrefix(name, "on") {
				t.Errorf("%s contains executable inline handler %q", path, name)
			}
		}
		if id := attrValue(node, "id"); id != "" {
			ids[id] = true
		}
	}
	for _, control := range controls {
		id := attrValue(control, "id")
		if attrValue(control, "aria-label") == "" && attrValue(control, "aria-labelledby") == "" &&
			(id == "" || !labels[id] && !hasAncestor(control, "label")) {
			t.Errorf("%s contains an unlabeled %s control (id=%q)", path, control.Data, id)
		}
	}
	if mainCount != 1 || h1Count != 1 {
		t.Errorf("%s has %d main landmarks and %d h1 headings; want exactly one each", path, mainCount, h1Count)
	}
	if mainNode == nil || attrValue(mainNode, "id") != "main-content" {
		t.Errorf("%s main landmark does not have id=main-content", path)
	}
	if headerNode == nil {
		t.Errorf("%s has no shared header", path)
	} else {
		assertHeaderElements(t, path, headerNode)
	}
	assertFirstFocusableSkipLinks(t, path, doc)
	for _, node := range nodes {
		if node.Type != htmlparser.ElementNode {
			continue
		}
		if node.Data == "form" && strings.EqualFold(attrValue(node, "method"), http.MethodPost) && !hasHiddenField(node, "csrf_token") {
			t.Errorf("%s has a POST form without csrf_token", path)
		}
		if node.Data != "a" {
			continue
		}
		href := strings.TrimSpace(attrValue(node, "href"))
		if href == "" {
			continue
		}
		linkURL, err := url.Parse(href)
		if err != nil {
			t.Errorf("%s has invalid link %q: %v", path, href, err)
			continue
		}
		if linkURL.IsAbs() && linkURL.Host != "example.com" || linkURL.Host != "" && linkURL.Host != "example.com" {
			continue
		}
		if linkURL.Path == "" {
			if linkURL.Fragment != "" && !ids[linkURL.Fragment] {
				t.Errorf("%s has broken fragment link %q", path, href)
			}
			continue
		}
		if linkURL.Fragment != "" && linkURL.Path == path && !ids[linkURL.Fragment] {
			t.Errorf("%s has broken fragment link %q", path, href)
		}
		if resolveLink != nil {
			if status := resolveLink(href); status < 200 || status >= 400 {
				t.Errorf("%s links to unresolved internal path %q (HTTP %d)", path, href, status)
			}
		}
	}
	assertHubBreadcrumb(t, path, nodes)
}

func assertFirstFocusableSkipLinks(t *testing.T, path string, doc *htmlparser.Node) {
	t.Helper()
	focusable := make([]*htmlparser.Node, 0, 4)
	walkHTML(doc, func(node *htmlparser.Node) {
		if node.Type != htmlparser.ElementNode {
			return
		}
		if node.Data == "a" && attrValue(node, "href") != "" || node.Data == "button" || node.Data == "select" || node.Data == "textarea" {
			focusable = append(focusable, node)
			return
		}
		if node.Data == "input" && !strings.EqualFold(attrValue(node, "type"), "hidden") {
			focusable = append(focusable, node)
		}
	})
	want := []string{"#main-content", "#navigation"}
	if len(focusable) < len(want) {
		t.Errorf("%s has only %d focusable elements", path, len(focusable))
		return
	}
	for index, href := range want {
		if focusable[index].Data != "a" || attrValue(focusable[index], "href") != href {
			t.Errorf("%s focusable element %d is not the required skip link %q", path, index+1, href)
		}
	}
}

func assertHeaderElements(t *testing.T, path string, header *htmlparser.Node) {
	t.Helper()
	children := elementChildren(header)
	if len(children) != 4 && len(children) != 5 {
		t.Errorf("%s header has %d direct elements, want 4 built-in elements and an optional operator fragment", path, len(children))
		return
	}
	want := []struct{ tag, class string }{{"a", "site-brand"}, {"nav", "nav-links"}, {"label", "nav-toggle"}, {"div", "site-header-actions"}}
	for index, expected := range want {
		if children[index].Data != expected.tag || !hasClass(children[index], expected.class) {
			t.Errorf("%s header element %d = <%s class=%q>, want <%s class=%q>", path, index+1, children[index].Data, attrValue(children[index], "class"), expected.tag, expected.class)
		}
	}
}

func assertHubBreadcrumb(t *testing.T, path string, nodes []*htmlparser.Node) {
	t.Helper()
	var hub string
	switch {
	case strings.HasPrefix(path, "/server/help/"):
		hub = "/server/help"
	case strings.HasPrefix(path, "/server/preferences/"):
		hub = "/server/preferences"
	case strings.HasPrefix(path, "/server/security/"):
		hub = "/server/security"
	}
	count, found := 0, false
	for _, node := range nodes {
		if node.Type != htmlparser.ElementNode || node.Data != "nav" || !hasClass(node, "breadcrumb") {
			continue
		}
		count++
		for child := node.FirstChild; child != nil; child = child.NextSibling {
			if child.Type == htmlparser.ElementNode && child.Data == "a" {
				link, err := url.Parse(attrValue(child, "href"))
				if err == nil {
					linkPath := strings.TrimRight(link.Path, "/")
					hubPath := strings.TrimRight(hub, "/")
					if linkPath == hubPath || strings.HasSuffix(linkPath, hubPath) {
						found = true
					}
				}
			}
		}
	}
	if hub == "" && count != 0 {
		t.Errorf("%s is a hub or top-level page but has %d breadcrumbs", path, count)
	}
	if hub != "" && (count != 1 || !found) {
		t.Errorf("%s has %d breadcrumbs with hub link present=%t; want one link to %s", path, count, found, hub)
	}
}

func hasHiddenField(node *htmlparser.Node, name string) bool {
	found := false
	walkHTML(node, func(child *htmlparser.Node) {
		if child.Type == htmlparser.ElementNode && child.Data == "input" && strings.EqualFold(attrValue(child, "type"), "hidden") && attrValue(child, "name") == name {
			found = true
		}
	})
	return found
}

func hasDescendant(node *htmlparser.Node, tag string) bool {
	found := false
	walkHTML(node, func(child *htmlparser.Node) {
		if child != node && child.Type == htmlparser.ElementNode && child.Data == tag {
			found = true
		}
	})
	return found
}

func hasAncestorClass(node *htmlparser.Node, class string) bool {
	for parent := node.Parent; parent != nil; parent = parent.Parent {
		if hasClass(parent, class) {
			return true
		}
	}
	return false
}

func hasAncestor(node *htmlparser.Node, tag string) bool {
	for parent := node.Parent; parent != nil; parent = parent.Parent {
		if parent.Type == htmlparser.ElementNode && parent.Data == tag {
			return true
		}
	}
	return false
}

func hasClass(node *htmlparser.Node, class string) bool {
	for _, value := range strings.Fields(attrValue(node, "class")) {
		if value == class {
			return true
		}
	}
	return false
}

func attr(node *htmlparser.Node, name string) (htmlparser.Attribute, bool) {
	for _, attribute := range node.Attr {
		if strings.EqualFold(attribute.Key, name) {
			return attribute, true
		}
	}
	return htmlparser.Attribute{}, false
}

func attrValue(node *htmlparser.Node, name string) string {
	attribute, _ := attr(node, name)
	return attribute.Val
}

func elementChildren(node *htmlparser.Node) []*htmlparser.Node {
	children := make([]*htmlparser.Node, 0)
	for child := node.FirstChild; child != nil; child = child.NextSibling {
		if child.Type == htmlparser.ElementNode {
			children = append(children, child)
		}
	}
	return children
}

func nodeText(node *htmlparser.Node) string {
	var result strings.Builder
	walkHTML(node, func(child *htmlparser.Node) {
		if child.Type == htmlparser.TextNode {
			result.WriteString(child.Data)
		}
	})
	return result.String()
}

func nodeHTML(node *htmlparser.Node) string {
	var result bytes.Buffer
	if err := htmlparser.Render(&result, node); err != nil {
		return err.Error()
	}
	return result.String()
}

func walkHTML(node *htmlparser.Node, visit func(*htmlparser.Node)) {
	visit(node)
	for child := node.FirstChild; child != nil; child = child.NextSibling {
		walkHTML(child, visit)
	}
}
