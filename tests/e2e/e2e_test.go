//go:build e2e

package e2e

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime/debug"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/emulation"
	"github.com/chromedp/cdproto/network"
	"github.com/chromedp/cdproto/runtime"
	"github.com/chromedp/chromedp"
	"github.com/chromedp/chromedp/remote"
	htmlparser "golang.org/x/net/html"
)

// axeCoreScript is pinned to the upstream axe-core v4.14.0 release.
//
//go:embed vendor/axe.min.js
var axeCoreScript string

func baseURL(t *testing.T) string {
	t.Helper()
	base := strings.TrimRight(os.Getenv("CITYLIST_BASE_URL"), "/")
	if base == "" {
		t.Fatal("CITYLIST_BASE_URL must point to the running Citylist server")
	}
	return base
}

func browserContext(t *testing.T) context.Context {
	t.Helper()
	endpoint := os.Getenv("CHROME_REMOTE_DEBUGGING_URL")
	if endpoint == "" {
		t.Fatal("CHROME_REMOTE_DEBUGGING_URL must point to the headless Chromium CDP endpoint")
	}
	ctx, cancel := remote.NewAllocator(context.Background(), endpoint)
	t.Cleanup(cancel)
	ctx, cancel = chromedp.NewContext(ctx)
	t.Cleanup(cancel)
	ctx, cancel = context.WithTimeout(ctx, 25*time.Minute)
	t.Cleanup(cancel)
	return ctx
}

func TestOrdinaryTabRemovesStaleServiceWorkerAndCaches(t *testing.T) {
	ctx := browserContext(t)
	saveBrowserFailure(t, ctx)
	if _, err := chromedp.Run(ctx, chromedp.Navigate(baseURL(t)+"/search")); err != nil {
		t.Fatalf("open ordinary tab: %v", err)
	}
	seeded, err := chromedp.Run(ctx, chromedp.Evaluate[bool](`(async()=>{
		if (!('serviceWorker' in navigator)) return false;
		await navigator.serviceWorker.register('/sw.js', {scope: '/'});
		const cache = await caches.open('citylist-cache-previous-release');
		await cache.put('/__offline/previous-release', new Response('stale content'));
		return true;
	})()`, chromedp.EvalAwaitPromise))
	if err != nil {
		t.Fatalf("seed previous-release service worker and cache: %v", err)
	}
	if !seeded {
		t.Fatal("browser did not enable service workers for the test origin")
	}
	if _, err := chromedp.Run(ctx, chromedp.Navigate(baseURL(t)+"/search")); err != nil {
		t.Fatalf("reload ordinary tab: %v", err)
	}
	cleaned, err := chromedp.Run(ctx, chromedp.Evaluate[bool](`(async()=>{
		const deadline = Date.now() + 15000;
		do {
			const registrations = await navigator.serviceWorker.getRegistrations();
			const cachesLeft = (await caches.keys()).filter((name) => name.startsWith('citylist-'));
			if (registrations.every((registration) => registration.scope !== new URL('/', location.origin).href) && cachesLeft.length === 0) return true;
			await new Promise((resolve) => setTimeout(resolve, 100));
		} while (Date.now() < deadline);
		return false;
	})()`, chromedp.EvalAwaitPromise))
	if err != nil || !cleaned {
		t.Fatalf("ordinary tab retained a stale service worker or cache (cleaned=%t): %v", cleaned, err)
	}
}

func TestTier3ServiceWorkerUsesOfflineVariantAndRecovers(t *testing.T) {
	ctx := browserContext(t)
	saveBrowserFailure(t, ctx)
	if _, err := chromedp.Call(ctx, network.Enable, network.EnableParams{}); err != nil {
		t.Fatalf("enable browser network events: %v", err)
	}
	if err := chromedp.Do(ctx, chromedp.Navigate(baseURL(t)+"/server/about")); err != nil {
		t.Fatalf("open public page before worker registration: %v", err)
	}
	ready, err := chromedp.Run(ctx, chromedp.Evaluate[bool](`(async()=>{
		const registration = await navigator.serviceWorker.register('/sw.js', {scope: '/'});
		await navigator.serviceWorker.ready;
		const cacheName = (await caches.keys()).find((name) => name.startsWith('citylist-cache-'));
		if (cacheName) {
			const cache = await caches.open(cacheName);
			for (const request of await cache.keys()) {
				if (new URL(request.url).pathname.endsWith('/static/js/app.js')) await cache.delete(request);
			}
		}
		const deadline = Date.now() + 10000;
		while (!navigator.serviceWorker.controller && Date.now() < deadline) {
			await new Promise((resolve) => setTimeout(resolve, 100));
		}
		return Boolean(registration.active && navigator.serviceWorker.controller);
	})()`, chromedp.EvalAwaitPromise))
	if err != nil || !ready {
		t.Fatalf("service worker did not activate and control the public page: active=%t error=%v", ready, err)
	}
	variant, err := chromedp.Run(ctx, chromedp.Evaluate[string](`document.querySelector('meta[name="offline-variant"]')?.content || ''`))
	if err != nil || variant == "" {
		t.Fatalf("public page has no offline variant: %q (%v)", variant, err)
	}
	if _, err := chromedp.Run(ctx, chromedp.Evaluate[bool](`navigator.serviceWorker.controller.postMessage({type:'OFFLINE_VARIANT',variant:document.querySelector('meta[name="offline-variant"]').content});true`)); err != nil {
		t.Fatalf("post the active offline variant: %v", err)
	}
	if _, err := chromedp.Call(ctx, network.SetBlockedURLs, network.SetBlockedURLsParams{URLPatterns: []*network.BlockPattern{{URLPattern: "http://citylist.localhost/static/js/app.js*", Block: true}}}); err != nil {
		t.Fatalf("block cached application script: %v", err)
	}
	if err := chromedp.Do(ctx, chromedp.Navigate(baseURL(t)+"/server/about")); err != nil {
		t.Fatalf("cache eligible public page without running ordinary-tab cleanup: %v", err)
	}
	cached, err := chromedp.Run(ctx, chromedp.Evaluate[bool](`(async()=>{
		const variant = document.querySelector('meta[name="offline-variant"]')?.content || '';
		const name = (await caches.keys()).find((key) => key.startsWith('citylist-cache-'));
		if (!name || !variant) return false;
		const keys = await (await caches.open(name)).keys();
		return keys.some((key) => new URL(key.url).pathname.includes('/__offline/' + variant + '/server/about'));
	})()`, chromedp.EvalAwaitPromise))
	if err != nil || !cached {
		t.Fatalf("eligible page was not cached under its synthetic offline variant (cached=%t): %v", cached, err)
	}
	if _, err := chromedp.Call(ctx, network.OverrideNetworkState, network.OverrideNetworkStateParams{Offline: true, DownloadThroughput: -1, UploadThroughput: -1}); err != nil {
		t.Fatalf("set browser offline: %v", err)
	}
	offline := true
	if _, err := chromedp.Call(ctx, network.EmulateNetworkConditionsByRule, network.EmulateNetworkConditionsByRuleParams{EmulateOfflineServiceWorker: &offline, MatchedNetworkConditions: []*network.Conditions{{Offline: true, DownloadThroughput: -1, UploadThroughput: -1}}}); err != nil {
		t.Fatalf("emulate offline network conditions: %v", err)
	}
	if err := chromedp.Do(ctx, chromedp.Navigate(baseURL(t)+"/server/about")); err != nil {
		t.Fatalf("load matching cached public page while offline: %v", err)
	}
	matched, err := chromedp.Run(ctx, chromedp.Evaluate[bool](`document.body.innerText.includes('GeoNames')`))
	if err != nil || !matched {
		t.Fatalf("offline variant did not return the matching public page (matched=%t): %v", matched, err)
	}
	if _, err := chromedp.Call(ctx, network.OverrideNetworkState, network.OverrideNetworkStateParams{Offline: false, DownloadThroughput: -1, UploadThroughput: -1}); err != nil {
		t.Fatalf("restore browser network: %v", err)
	}
	online := false
	if _, err := chromedp.Call(ctx, network.EmulateNetworkConditionsByRule, network.EmulateNetworkConditionsByRuleParams{EmulateOfflineServiceWorker: &online, MatchedNetworkConditions: []*network.Conditions{{Offline: false, DownloadThroughput: -1, UploadThroughput: -1}}}); err != nil {
		t.Fatalf("restore network after offline fallback: %v", err)
	}
	if err := chromedp.Do(ctx, chromedp.Navigate(baseURL(t)+"/server/about")); err != nil {
		t.Fatalf("reload public page after network restoration: %v", err)
	}
	recovered, err := chromedp.Run(ctx, chromedp.Evaluate[bool](`(async()=>{
		const deadline = Date.now() + 15000;
		while (Date.now() < deadline) {
			if (document.body.innerText.includes('GeoNames')) return true;
			await new Promise((resolve) => setTimeout(resolve, 100));
		}
		return false;
	})()`, chromedp.EvalAwaitPromise))
	if err != nil || !recovered {
		t.Fatalf("page did not recover after network restoration (recovered=%t): %v", recovered, err)
	}
}

func saveBrowserFailure(t *testing.T, ctx context.Context) {
	t.Helper()
	t.Cleanup(func() {
		if !t.Failed() {
			return
		}
		dir := os.Getenv("E2E_ARTIFACT_DIR")
		if dir == "" {
			projectName, projectOrg := "citylist", "apimgr"
			if info, ok := debug.ReadBuildInfo(); ok {
				parts := strings.Split(info.Main.Path, "/")
				if len(parts) >= 2 {
					projectName, projectOrg = parts[len(parts)-1], parts[len(parts)-2]
				}
			}
			parent := filepath.Join(os.TempDir(), projectOrg)
			if err := os.MkdirAll(parent, 0700); err != nil {
				t.Errorf("create project-scoped artifact directory: %v", err)
				return
			}
			var err error
			dir, err = os.MkdirTemp(parent, projectName+"-")
			if err != nil {
				t.Errorf("create project-scoped artifact directory: %v", err)
				return
			}
			if err := os.Chmod(dir, 0700); err != nil {
				t.Errorf("restrict artifact directory permissions: %v", err)
				return
			}
		}
		captureCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		page, _ := chromedp.Run(captureCtx, chromedp.OuterHTML(chromedp.CSS("html")))
		screenshot, _ := chromedp.Run(captureCtx, chromedp.CaptureScreenshot())
		_ = os.WriteFile(filepath.Join(dir, strings.ReplaceAll(t.Name(), "/", "-")+".html"), []byte(page), 0600)
		_ = os.WriteFile(filepath.Join(dir, strings.ReplaceAll(t.Name(), "/", "-")+".png"), screenshot, 0600)
	})
}

func getPage(t *testing.T, path string) (int, string) {
	t.Helper()
	client := &http.Client{Timeout: 15 * time.Second}
	request, err := http.NewRequest(http.MethodGet, baseURL(t)+path, nil)
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Accept", "text/html")
	request.Header.Set("User-Agent", "Mozilla/5.0 CitylistE2E/1.0")
	resp, err := client.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode, string(body)
}

func assertPageAccessibility(t *testing.T, source string) {
	t.Helper()
	document, err := htmlparser.Parse(strings.NewReader(source))
	if err != nil {
		t.Fatalf("parse rendered HTML: %v", err)
	}
	var elements []*htmlparser.Node
	var walk func(*htmlparser.Node)
	walk = func(node *htmlparser.Node) {
		if node.Type == htmlparser.ElementNode {
			elements = append(elements, node)
		}
		for child := node.FirstChild; child != nil; child = child.NextSibling {
			walk(child)
		}
	}
	walk(document)
	attribute := func(node *htmlparser.Node, name string) string {
		for _, item := range node.Attr {
			if item.Key == name {
				return item.Val
			}
		}
		return ""
	}
	ids, labels := map[string]bool{}, map[string]bool{}
	landmarks := map[string]bool{}
	for _, node := range elements {
		if id := attribute(node, "id"); id != "" {
			ids[id] = true
		}
		if node.Data == "label" {
			labels[attribute(node, "for")] = true
		}
		switch node.Data {
		case "main", "nav", "header", "footer":
			landmarks[node.Data] = true
		}
	}
	if !ids["main-content"] || !landmarks["main"] || !landmarks["nav"] {
		t.Errorf("page is missing the main-content skip target or main/navigation landmarks")
	}
	firstFocusable := ""
	for _, node := range elements {
		if node.Data == "a" && strings.Contains(attribute(node, "class"), "skip-link") {
			firstFocusable = attribute(node, "href")
			break
		}
	}
	if firstFocusable != "#main-content" {
		t.Errorf("first skip link target = %q, want #main-content", firstFocusable)
	}
	lastHeading := 0
	lastHeadingText := ""
	hasHeading := false
	h1Count := 0
	for _, node := range elements {
		switch node.Data {
		case "img":
			if _, exists := func() (string, bool) {
				for _, item := range node.Attr {
					if item.Key == "alt" {
						return item.Val, true
					}
				}
				return "", false
			}(); !exists {
				t.Errorf("image is missing an alt attribute")
			}
		case "input", "select", "textarea":
			if node.Data == "input" && strings.EqualFold(attribute(node, "type"), "hidden") {
				continue
			}
			id := attribute(node, "id")
			if id == "" || !labels[id] && attribute(node, "aria-label") == "" && attribute(node, "aria-labelledby") == "" {
				if !hasLabelAncestor(node) {
					t.Errorf("%s control %q has no associated label", node.Data, attribute(node, "name"))
				}
			}
		default:
			if len(node.Data) == 2 && node.Data[0] == 'h' && node.Data[1] >= '1' && node.Data[1] <= '6' {
				if hiddenFromAccessibilityTree(node) {
					continue
				}
				level := int(node.Data[1] - '0')
				if level == 1 {
					h1Count++
				}
				if !hasHeading && level != 1 {
					t.Errorf("first heading is h%d, want h1", level)
				}
				if hasHeading && level > lastHeading+1 {
					t.Errorf("heading hierarchy jumps from h%d %q to h%d %q", lastHeading, lastHeadingText, level, renderedNodeText(node))
				}
				hasHeading, lastHeading, lastHeadingText = true, level, renderedNodeText(node)
			}
		}
	}
	if !hasHeading {
		t.Errorf("page has no heading")
	}
	if h1Count != 1 {
		t.Errorf("page has %d visible h1 headings, want exactly one", h1Count)
	}
	for _, target := range []string{"#main-content", "#navigation"} {
		found := false
		for _, node := range elements {
			if node.Data == "a" && strings.Contains(attribute(node, "class"), "skip-link") && attribute(node, "href") == target {
				found = true
			}
		}
		if !found {
			t.Errorf("page is missing skip link to %s", target)
		}
	}
}

func renderedNodeText(node *htmlparser.Node) string {
	var text strings.Builder
	var walk func(*htmlparser.Node)
	walk = func(current *htmlparser.Node) {
		if current.Type == htmlparser.TextNode {
			text.WriteString(current.Data)
		}
		for child := current.FirstChild; child != nil; child = child.NextSibling {
			walk(child)
		}
	}
	walk(node)
	return strings.Join(strings.Fields(text.String()), " ")
}

func hiddenFromAccessibilityTree(node *htmlparser.Node) bool {
	for current := node; current != nil; current = current.Parent {
		for _, attribute := range current.Attr {
			switch strings.ToLower(attribute.Key) {
			case "hidden":
				return true
			case "aria-hidden":
				if strings.EqualFold(attribute.Val, "true") {
					return true
				}
			case "style":
				style := strings.ToLower(strings.ReplaceAll(attribute.Val, " ", ""))
				if strings.Contains(style, "display:none") || strings.Contains(style, "visibility:hidden") {
					return true
				}
			}
		}
		if current.Type == htmlparser.ElementNode && current.Data == "dialog" {
			open := false
			for _, attribute := range current.Attr {
				if attribute.Key == "open" {
					open = true
					break
				}
			}
			if !open {
				return true
			}
		}
	}
	return false
}

func hasLabelAncestor(node *htmlparser.Node) bool {
	for parent := node.Parent; parent != nil; parent = parent.Parent {
		if parent.Type == htmlparser.ElementNode && parent.Data == "label" {
			return true
		}
	}
	return false
}

func TestTier1SSRFeaturePages(t *testing.T) {
	pages := []struct {
		path    string
		content string
	}{
		{path: "/", content: "Citylist"},
		{path: "/search?q=London&country=GB", content: "London"},
		{path: "/search?type=zip&q=10001", content: "New York"},
		{path: "/coordinates?lat=51.5072&lon=-0.1276&radius=25", content: "London"},
		{path: "/server/about", content: "Citylist"},
		{path: "/server/help", content: "Citylist"},
		{path: "/server/help/mcp", content: "MCP"},
		{path: "/server/contact", content: "Contact"},
		{path: "/server/security", content: "Security"},
		{path: "/server/security/policy", content: "Security"},
		{path: "/server/security/thanks", content: "Security"},
		{path: "/server/privacy", content: "Privacy"},
		{path: "/server/dpo", content: "DPO"},
		{path: "/server/terms", content: "Terms"},
		{path: "/server/preferences", content: "Preferences"},
		{path: "/server/preferences/tokens", content: "Token"},
		{path: "/server/preferences/sync", content: "Preferences"},
		{path: "/server/docs/swagger", content: "OpenAPI"},
		{path: "/server/docs/graphql", content: "GraphQL"},
	}
	for _, page := range pages {
		t.Run(page.path, func(t *testing.T) {
			code, html := getPage(t, page.path)
			if code != http.StatusOK {
				t.Fatalf("GET %s returned %d", page.path, code)
			}
			for _, marker := range []string{"<!doctype html>", "<title>", "<meta charset=", "name=\"viewport\"", "<main"} {
				if !strings.Contains(strings.ToLower(html), marker) {
					t.Errorf("SSR response lacks %q", marker)
				}
			}
			if !strings.Contains(strings.ToLower(html), strings.ToLower(page.content)) {
				t.Errorf("SSR response lacks real page content %q", page.content)
			}
			assertPageAccessibility(t, html)
		})
	}

	code, html := getPage(t, "/search?q=x")
	if code != http.StatusBadRequest || !strings.Contains(html, "alert-error") {
		t.Errorf("invalid search should render a 400 page with a server-side error; got %d", code)
	}
	code, html = getPage(t, "/__citylist_e2e_missing_route__")
	if code != http.StatusNotFound || !strings.Contains(html, "404") {
		t.Errorf("unknown path should render a themed 404; got %d", code)
	}
}

func TestTier3BrowserSearchPreferencesAndResponsiveLayout(t *testing.T) {
	ctx := browserContext(t)
	saveBrowserFailure(t, ctx)
	runStep := func(name string, actions ...chromedp.Action[chromedp.Void]) {
		stepCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		if err := chromedp.Do(stepCtx, actions...); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}
	var mu sync.Mutex
	var failed []string
	var consoleErrors []string
	if err := chromedp.Listen(ctx, func(event any) {
		mu.Lock()
		defer mu.Unlock()
		switch e := event.(type) {
		case *network.EventLoadingFailed:
			failed = append(failed, e.ErrorText)
		case *runtime.EventExceptionThrown:
			consoleErrors = append(consoleErrors, e.ExceptionDetails.Text)
		case *runtime.EventConsoleAPICalled:
			if e.Type == runtime.ConsoleAPICalledTypeError {
				consoleErrors = append(consoleErrors, "console.error")
			}
		}
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := chromedp.Call(ctx, network.Enable, network.EnableParams{}); err != nil {
		t.Fatal(err)
	}
	runStep("navigate to city search", chromedp.Navigate(baseURL(t)+"/search"))
	runStep("dismiss cookie consent", chromedp.Click(chromedp.CSS(".cookie-banner .btn-decline")), chromedp.WaitNotPresent(chromedp.CSS(".cookie-banner")))
	runStep("wait for city search form after consent", chromedp.WaitVisible(chromedp.CSS("#query")))
	runStep("set city search query", chromedp.SetValue(chromedp.CSS("#query"), "London"))
	runStep("set city search country", chromedp.SetValue(chromedp.CSS("#country"), "GB"))
	runStep("submit city search", chromedp.Click(chromedp.CSS("#searchForm button[type=submit]")))
	runStep("wait for city search results", chromedp.WaitVisible(chromedp.CSS("#resultsList article header h3")))
	page, err := chromedp.Run(ctx, chromedp.OuterHTML(chromedp.CSS("html")))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(page, "London") {
		t.Fatal("enhanced city search did not render a London result")
	}
	searchURL, err := chromedp.Run(ctx, chromedp.Evaluate[string](`location.search`))
	if err != nil || !strings.Contains(searchURL, "q=London") || !strings.Contains(searchURL, "country=GB") {
		t.Fatalf("city search state is not shareable in the URL: %q (%v)", searchURL, err)
	}
	if err := chromedp.Do(ctx,
		chromedp.SetValue(chromedp.CSS("#searchType"), "zip"),
		chromedp.SetValue(chromedp.CSS("#query"), "10001"),
		chromedp.Click(chromedp.CSS("#searchForm button[type=submit]")),
	); err != nil {
		t.Fatal(err)
	}
	if _, err := chromedp.Run(ctx, chromedp.Poll[string](`document.querySelector('#resultsList article header h3')?.textContent.includes('New York') ? 'New York' : ''`, chromedp.WithPollingTimeout(15*time.Second))); err != nil {
		t.Fatalf("enhanced ZIP lookup did not render its real result: %v", err)
	}
	page, err = chromedp.Run(ctx, chromedp.OuterHTML(chromedp.CSS("html")))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(page, "10001") || !strings.Contains(page, "New York") {
		t.Fatal("enhanced ZIP lookup did not render its real result")
	}
	searchURL, err = chromedp.Run(ctx, chromedp.Evaluate[string](`location.search`))
	if err != nil || !strings.Contains(searchURL, "type=zip") || !strings.Contains(searchURL, "q=10001") {
		t.Fatalf("ZIP search state is not shareable in the URL: %q (%v)", searchURL, err)
	}
	labels, err := chromedp.Run(ctx, chromedp.Evaluate[[]string](`[
		document.querySelector('#queryLabel').textContent.trim(),
		document.querySelector('#searchSubmitLabel').textContent.trim(),
		document.querySelector('#resultCount').textContent.trim(),
		document.querySelector('#searchType').form.dataset.zipLabel,
		document.querySelector('#searchType').form.dataset.zipSubmit,
		document.querySelector('#searchType').form.dataset.zipFound
	]`))
	if err != nil {
		t.Fatal(err)
	}
	if len(labels) != 6 || labels[0] != labels[3] || labels[1] != labels[4] || labels[2] != labels[5] {
		t.Fatalf("search type labels or ZIP result text were not updated: %v", labels)
	}
	const missingQuery = "CitylistNoSuchCityTestQuery"
	if err := chromedp.Do(ctx, chromedp.SetValue(chromedp.CSS("#searchType"), "city")); err != nil {
		t.Fatal(err)
	}
	if _, err := chromedp.Run(ctx, chromedp.Evaluate[bool](`document.querySelector('#searchType').dispatchEvent(new Event('change',{bubbles:true}));true`)); err != nil {
		t.Fatal(err)
	}
	if _, err := chromedp.Run(ctx, chromedp.Evaluate[bool](`document.querySelector('#country').value='';true`)); err != nil {
		t.Fatal(err)
	}
	if err := chromedp.Do(ctx,
		chromedp.SetValue(chromedp.CSS("#query"), missingQuery),
		chromedp.Click(chromedp.CSS("#searchForm button[type=submit]")),
	); err != nil {
		t.Fatal(err)
	}
	if _, err := chromedp.Run(ctx, chromedp.Poll[bool](`!document.querySelector('#emptyState').hidden && document.querySelector('[data-js-empty-description]').textContent.includes('CitylistNoSuchCityTestQuery')`, chromedp.WithPollingTimeout(15*time.Second))); err != nil {
		t.Fatalf("empty search did not repeat its query in the translated guidance: %v", err)
	}
	runStep("navigate to coordinate search", chromedp.Navigate(baseURL(t)+"/coordinates"))
	runStep("set coordinates and radius",
		chromedp.SetValue(chromedp.CSS("#lat"), "51.5072"),
		chromedp.SetValue(chromedp.CSS("#lon"), "-0.1276"),
		chromedp.SetValue(chromedp.CSS("#radius"), "25"),
	)
	runStep("submit coordinate search", chromedp.Click(chromedp.CSS("#coordForm button[type=submit]")))
	runStep("wait for nearby-city results", chromedp.WaitVisible(chromedp.CSS("#resultsList article header h3")))
	page, err = chromedp.Run(ctx, chromedp.OuterHTML(chromedp.CSS("html")))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(page, "London") {
		t.Fatal("enhanced coordinate search did not render a nearby London result")
	}
	coordinateURL, err := chromedp.Run(ctx, chromedp.Evaluate[string](`location.search`))
	if err != nil || !strings.Contains(coordinateURL, "lat=51.5072") || !strings.Contains(coordinateURL, "lon=-0.1276") {
		t.Fatalf("coordinate search state is not shareable in the URL: %q (%v)", coordinateURL, err)
	}
	countText, err := chromedp.Run(ctx, chromedp.Evaluate[string](`document.querySelector('#resultCount').textContent.trim()`))
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(countText) == "" || countText == "1" {
		t.Fatalf("coordinate result count is not localized: %q", countText)
	}

	if _, err := chromedp.Call(ctx, emulation.SetDeviceMetricsOverride, emulation.SetDeviceMetricsOverrideParams{
		Width: 375, Height: 812, DeviceScaleFactor: 1, Mobile: false,
	}); err != nil {
		t.Fatal(err)
	}
	if err := chromedp.Do(ctx, chromedp.Navigate(baseURL(t)+"/search")); err != nil {
		t.Fatal(err)
	}
	noHorizontalOverflow, err := chromedp.Run(ctx, chromedp.Evaluate[bool](`document.documentElement.scrollWidth <= window.innerWidth`))
	if err != nil {
		t.Fatal(err)
	}
	if !noHorizontalOverflow {
		overflow, _ := chromedp.Run(ctx, chromedp.Evaluate[string](`JSON.stringify(Array.from(document.querySelectorAll("body *")).map(element => { const rect = element.getBoundingClientRect(); return {tag: element.tagName, id: element.id, className: typeof element.className === "string" ? element.className : "", left: Math.round(rect.left), right: Math.round(rect.right), width: Math.round(rect.width)}; }).filter(rect => rect.left < 0 || rect.right > innerWidth).slice(0, 8))`))
		t.Errorf("375px viewport has horizontal page overflow: %s", overflow)
	}
	navigationUsable, err := chromedp.Run(ctx, chromedp.Evaluate[bool](`document.querySelectorAll("#navigation a.nav-link").length > 0 && Array.from(document.querySelectorAll("#navigation a.nav-link")).every(link => link.getBoundingClientRect().width > 0)`))
	if err != nil {
		t.Fatal(err)
	}
	if !navigationUsable {
		if err := chromedp.Do(ctx, chromedp.Click(chromedp.CSS(".nav-toggle"))); err != nil {
			t.Fatal(err)
		}
		navigationUsable, err = chromedp.Run(ctx, chromedp.Evaluate[bool](`document.querySelectorAll("#nav-panel a.nav-link").length > 0 && Array.from(document.querySelectorAll("#nav-panel a.nav-link")).every(link => { const r = link.getBoundingClientRect(); return r.width >= 44 && r.height >= 44; })`))
		if err != nil {
			t.Fatal(err)
		}
		if !navigationUsable {
			t.Error("mobile drawer navigation links are not usable at a 375px viewport")
		}
	}

	if err := chromedp.Do(ctx, chromedp.Navigate(baseURL(t)+"/server/preferences")); err != nil {
		t.Fatal(err)
	}
	initialBackground, err := chromedp.Run(ctx, chromedp.Evaluate[string](`getComputedStyle(document.body).backgroundColor`))
	if err != nil {
		t.Fatal(err)
	}
	initialHeading, err := chromedp.Run(ctx, chromedp.Evaluate[string](`document.querySelector("h1").textContent.trim()`))
	if err != nil {
		t.Fatal(err)
	}
	if err := chromedp.Do(ctx,
		chromedp.SetValue(chromedp.CSS("#theme"), "light"),
		chromedp.SetValue(chromedp.CSS("#lang"), "es"),
	); err != nil {
		t.Fatal(err)
	}
	consentChecked, err := chromedp.Run(ctx, chromedp.Evaluate[bool](`(() => { const checkbox = document.querySelector("#consent-preferences"); checkbox.checked = true; return checkbox.checked; })()`))
	if err != nil {
		t.Fatal(err)
	}
	if !consentChecked {
		t.Fatal("could not enable preference-cookie consent")
	}
	preferenceFormState, err := chromedp.Run(ctx, chromedp.Evaluate[string](`JSON.stringify({theme:document.querySelector("#theme").value,lang:document.querySelector("#lang").value,consent:document.querySelector("#consent-preferences").checked})`))
	if err != nil {
		t.Fatal(err)
	}
	if preferenceFormState != `{"theme":"light","lang":"es","consent":true}` {
		t.Fatalf("browser did not prepare preference values for submission: %s", preferenceFormState)
	}
	if err := chromedp.Do(ctx, chromedp.Click(chromedp.CSS("#main-content form button[type=submit]")), chromedp.Sleep(500*time.Millisecond)); err != nil {
		t.Fatal(err)
	}
	if err := chromedp.Do(ctx, chromedp.Sleep(500*time.Millisecond), chromedp.Navigate(baseURL(t)+"/server/preferences")); err != nil {
		t.Fatal(err)
	}
	language, err := chromedp.Run(ctx, chromedp.Evaluate[string](`document.documentElement.lang`))
	if err != nil {
		t.Fatal(err)
	}
	theme, err := chromedp.Run(ctx, chromedp.Evaluate[string](`document.documentElement.className`))
	if err != nil {
		t.Fatal(err)
	}
	if language != "es" || !strings.Contains(theme, "theme-light") {
		t.Errorf("preferences did not apply; lang=%q class=%q", language, theme)
	}
	lightBackground, err := chromedp.Run(ctx, chromedp.Evaluate[string](`getComputedStyle(document.body).backgroundColor`))
	if err != nil {
		t.Fatal(err)
	}
	spanishHeading, err := chromedp.Run(ctx, chromedp.Evaluate[string](`document.querySelector("h1").textContent.trim()`))
	if err != nil {
		t.Fatal(err)
	}
	if lightBackground == initialBackground {
		t.Errorf("light theme did not change computed page background: %q", lightBackground)
	}
	if spanishHeading == initialHeading {
		t.Errorf("Spanish preference did not change rendered strings: heading=%q", spanishHeading)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(failed) > 0 {
		t.Errorf("failed browser requests: %v", failed)
	}
	if len(consoleErrors) > 0 {
		t.Errorf("browser JavaScript errors: %v", consoleErrors)
	}
}

func TestScrollableCodeRegionsAreKeyboardFocusable(t *testing.T) {
	ctx := browserContext(t)
	if _, err := chromedp.Run(ctx, chromedp.Navigate(baseURL(t)+"/server/help")); err != nil {
		t.Fatalf("navigate to help page: %v", err)
	}
	regions, err := chromedp.Run(ctx, chromedp.Evaluate[int](`document.querySelectorAll('.code-content').length`))
	if err != nil {
		t.Fatalf("count scrollable code regions: %v", err)
	}
	if regions == 0 {
		t.Fatal("help page did not render its code examples")
	}
	unfocusable, err := chromedp.Run(ctx, chromedp.Evaluate[int](`Array.from(document.querySelectorAll('.code-content')).filter(element => element.tabIndex < 0).length`))
	if err != nil {
		t.Fatalf("inspect code region keyboard access: %v", err)
	}
	if unfocusable != 0 {
		t.Fatalf("%d scrollable code regions are not keyboard-focusable", unfocusable)
	}
	if _, err := chromedp.Run(ctx, chromedp.Evaluate[bool](`new Function(`+strconv.Quote(axeCoreScript)+`)();true`)); err != nil {
		t.Fatalf("inject pinned axe-core: %v", err)
	}
	violations, err := chromedp.Run(ctx, chromedp.Evaluate[string](`axe.run(document,{runOnly:{type:'rule',values:['scrollable-region-focusable']}}).then(result=>JSON.stringify(result.violations.map(violation=>violation.nodes.map(node=>node.target))))`, chromedp.EvalAwaitPromise))
	if err != nil {
		t.Fatalf("scan scrollable code region accessibility: %v", err)
	}
	if violations != "[]" {
		t.Fatalf("scrollable code region accessibility violations: %s", violations)
	}
}

func registeredPagePaths(t *testing.T) []string {
	t.Helper()
	base, err := url.Parse(baseURL(t))
	if err != nil {
		t.Fatalf("parse server base URL: %v", err)
	}
	client := &http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{DisableCompression: true}}
	paths := make(map[string]struct{})
	seenSitemaps := make(map[string]struct{})
	type sitemapIndex struct {
		Files []struct {
			Location string `xml:"loc"`
		} `xml:"sitemap"`
	}
	type sitemap struct {
		URLs []struct {
			Location string `xml:"loc"`
		} `xml:"url"`
	}
	var readSitemap func(string)
	readSitemap = func(target string) {
		if _, ok := seenSitemaps[target]; ok {
			return
		}
		seenSitemaps[target] = struct{}{}
		sitemapURL, err := url.Parse(target)
		if err != nil {
			t.Fatalf("parse page registry sitemap URL %q: %v", target, err)
		}
		requestURL := base.Scheme + "://" + base.Host + sitemapURL.RequestURI()
		response, err := client.Get(requestURL)
		if err != nil {
			t.Fatalf("get page registry sitemap %s: %v", target, err)
		}
		defer response.Body.Close()
		if response.StatusCode != http.StatusOK {
			t.Fatalf("get page registry sitemap %s: status %d", target, response.StatusCode)
		}
		body, err := io.ReadAll(io.LimitReader(response.Body, 8<<20))
		if err != nil {
			t.Fatalf("read page registry sitemap %s: %v", target, err)
		}
		var index sitemapIndex
		if err := xml.Unmarshal(body, &index); err != nil {
			t.Fatalf("parse page registry sitemap %s: %v", target, err)
		}
		if len(index.Files) > 0 {
			for _, entry := range index.Files {
				readSitemap(entry.Location)
			}
			return
		}
		var document sitemap
		if err := xml.Unmarshal(body, &document); err != nil {
			t.Fatalf("parse page registry entries %s: %v", target, err)
		}
		for _, entry := range document.URLs {
			pageURL, err := url.Parse(entry.Location)
			if err != nil || (pageURL.Scheme != "http" && pageURL.Scheme != "https") || pageURL.Path == "" {
				t.Fatalf("sitemap contains an invalid page URL %q", entry.Location)
			}
			paths[pageURL.Path] = struct{}{}
		}
	}
	readSitemap(strings.TrimRight(baseURL(t), "/") + "/sitemap.xml")
	for _, hub := range []string{"/server/help", "/server/preferences"} {
		response, err := client.Get(strings.TrimRight(baseURL(t), "/") + hub)
		if err != nil {
			t.Fatalf("get page hub %s: %v", hub, err)
		}
		body, readErr := io.ReadAll(io.LimitReader(response.Body, 8<<20))
		closeErr := response.Body.Close()
		if readErr != nil || closeErr != nil || response.StatusCode != http.StatusOK {
			t.Fatalf("get page hub %s: status=%d read=%v close=%v", hub, response.StatusCode, readErr, closeErr)
		}
		document, err := htmlparser.Parse(strings.NewReader(string(body)))
		if err != nil {
			t.Fatalf("parse page hub %s: %v", hub, err)
		}
		var visit func(*htmlparser.Node)
		visit = func(node *htmlparser.Node) {
			if node.Type == htmlparser.ElementNode && node.Data == "a" {
				class := ""
				href := ""
				for _, attr := range node.Attr {
					switch attr.Key {
					case "class":
						class = attr.Val
					case "href":
						href = attr.Val
					}
				}
				if strings.Contains(" "+class+" ", " hub-link ") {
					pageURL, err := url.Parse(href)
					if err != nil || pageURL.Path == "" || !strings.HasPrefix(pageURL.Path, hub+"/") {
						t.Fatalf("hub %s contains invalid registry link %q", hub, href)
					}
					paths[pageURL.Path] = struct{}{}
				}
			}
			for child := node.FirstChild; child != nil; child = child.NextSibling {
				visit(child)
			}
		}
		visit(document)
	}
	for _, path := range []string{"/healthz", "/server/contact", "/server/healthz", "/server/security/report"} {
		paths[path] = struct{}{}
	}
	result := make([]string, 0, len(paths)+1)
	for path := range paths {
		result = append(result, path)
	}
	result = append(result, "/__citylist_e2e_missing_route__")
	sort.Strings(result)
	return result
}

func TestTier3RegisteredPagesAccessibilityAndViewportMatrix(t *testing.T) {
	ctx := browserContext(t)
	saveBrowserFailure(t, ctx)
	var consoleIssues []string
	var consoleMu sync.Mutex
	if err := chromedp.Listen(ctx, func(event any) {
		consoleMu.Lock()
		defer consoleMu.Unlock()
		switch value := event.(type) {
		case *runtime.EventExceptionThrown:
			consoleIssues = append(consoleIssues, value.ExceptionDetails.Text)
		case *runtime.EventConsoleAPICalled:
			if value.Type == runtime.ConsoleAPICalledTypeError || value.Type == runtime.ConsoleAPICalledTypeWarning {
				consoleIssues = append(consoleIssues, string(value.Type))
			}
		}
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := chromedp.Call(ctx, runtime.Enable, cdp.Empty{}); err != nil {
		t.Fatal(err)
	}
	pages := registeredPagePaths(t)
	viewports := [][2]int{{375, 812}, {1280, 800}}
	for _, path := range pages {
		for _, themeName := range []string{"dark", "light", "auto"} {
			for _, direction := range []string{"ltr", "rtl"} {
				for _, viewport := range viewports {
					if err := chromedp.Do(ctx, chromedp.EmulateViewport(int64(viewport[0]), int64(viewport[1])), chromedp.Navigate(baseURL(t)+path)); err != nil {
						t.Fatalf("render %s at %dx%d (%s, %s): %v", path, viewport[0], viewport[1], themeName, direction, err)
					}
					setupScript := `document.documentElement.classList.remove('theme-dark','theme-light','theme-auto'); document.documentElement.classList.add('theme-` + themeName + `'); document.documentElement.lang='` + map[bool]string{true: "ar", false: "en"}[direction == "rtl"] + `'; document.documentElement.dir='` + direction + `'; document.documentElement.style.fontSize=''; document.body.style.setProperty('overflow-x','visible','important'); document.documentElement.style.setProperty('overflow-x','visible','important'); getComputedStyle(document.documentElement).backgroundColor; for (const animation of document.getAnimations()) { try { animation.finish(); } catch {} } true`
					if _, err := chromedp.Run(ctx, chromedp.Evaluate[bool](setupScript)); err != nil {
						t.Fatalf("configure %s at %dx%d (%s, %s): %v", path, viewport[0], viewport[1], themeName, direction, err)
					}
					var layout struct {
						Width          int      `json:"width"`
						Inner          int      `json:"inner"`
						Unlabeled      int      `json:"unlabeled"`
						EmptySelects   int      `json:"emptySelects"`
						Outside        int      `json:"outside"`
						Overlaps       int      `json:"overlaps"`
						ZeroGaps       int      `json:"zeroGaps"`
						OutsideItems   []string `json:"outsideItems"`
						OverlapItems   []string `json:"overlapItems"`
						GapItems       []string `json:"gapItems"`
						InvalidParts   int      `json:"invalidParts"`
						RawText        bool     `json:"rawText"`
						TranslationKey bool     `json:"translationKey"`
						CLS            float64  `json:"cls"`
					}
					layoutScript := `JSON.stringify((()=>{const visible=e=>{const s=getComputedStyle(e),r=e.getBoundingClientRect();return s.display!=='none'&&s.visibility!=='hidden'&&Number(s.opacity)!==0&&r.width>0&&r.height>0};const label=e=>e.tagName.toLowerCase()+(e.id?'#'+e.id:'')+(typeof e.className==='string'&&e.className?'.'+e.className.trim().replace(/\s+/g,'.'):'');const describe=e=>{const r=e.getBoundingClientRect();return label(e)+(e.matches('a[href]')?'['+e.getAttribute('href')+']':'')+'@'+[r.left,r.top,r.width,r.height].map(Math.round).join(',')};const excluded='.nav-panel,.modal,.toast-container,.cookie-banner,.site-banner,.skip-link:not(:focus)';const elements=[...document.querySelectorAll('body *')];const intentionalScroll=e=>e.parentElement?.closest('.table-wrapper,.code-block');const outsideElements=elements.filter(e=>visible(e)&&!e.closest(excluded)&&!intentionalScroll(e)&&(e.getBoundingClientRect().left < -1||e.getBoundingClientRect().right > innerWidth+1));const outside=outsideElements.length;const outsideItems=outsideElements.slice(0,6).map(describe);const boxes=[...document.querySelectorAll('h1,h2,h3,p,li,a[href],button,input:not([type=hidden]),select,textarea,[role=switch],[role=radio],[role=tab]')].filter(visible).filter(e=>!e.closest(excluded));let overlaps=0;const overlapItems=[];for(let i=0;i<boxes.length;i++){for(let j=i+1;j<boxes.length;j++){const a=boxes[i],b=boxes[j];if(a.contains(b)||b.contains(a))continue;const x=a.getBoundingClientRect(),y=b.getBoundingClientRect();if(x.left<y.right-1&&x.right>y.left+1&&x.top<y.bottom-1&&x.bottom>y.top+1){overlaps++;if(overlapItems.length<6)overlapItems.push(describe(a)+' <> '+describe(b))}}}let zeroGaps=0;const gapItems=[];const flow=[...document.querySelectorAll('#main-content section,#main-content .section-card,#main-content .form-actions')];for(const current of flow){const next=current.nextElementSibling;if(!next||!visible(current)||!visible(next))continue;const isCardPair=current.matches('section,.section-card')&&next.matches('section,.section-card');const isActionFollowup=current.classList.contains('form-actions');if(!isCardPair&&!isActionFollowup)continue;const currentRect=current.getBoundingClientRect(),nextRect=next.getBoundingClientRect(),sameGridRow=current.parentElement===next.parentElement&&getComputedStyle(current.parentElement).display==='grid'&&Math.abs(currentRect.top-nextRect.top)<1;if(sameGridRow)continue;const gap=nextRect.top-currentRect.bottom;if(gap<1){zeroGaps++;if(gapItems.length<6)gapItems.push(describe(current)+' -> '+describe(next)+' gap='+Math.round(gap))}}const parts=[...document.querySelectorAll('.toggle-track,.toggle-thumb,.tile,.segmented-option')];const invalidParts=parts.filter(e=>{const r=e.getBoundingClientRect(),p=e.parentElement?.getBoundingClientRect();return !r.width||!r.height||!p||r.left<p.left-1||r.right>p.right+1||r.top<p.top-1||r.bottom>p.bottom+1}).length;const textWalker=document.createTreeWalker(document.body,NodeFilter.SHOW_TEXT);let text='';while(textWalker.nextNode()){const node=textWalker.currentNode,parent=node.parentElement;if(parent&&!parent.closest('pre,code,script,style,textarea,[hidden],[aria-hidden="true"]')&&visible(parent))text+=' '+node.nodeValue}return{width:document.documentElement.scrollWidth,inner:innerWidth,unlabeled:[...document.querySelectorAll('input:not([type=hidden]):not(.nav-checkbox),select,textarea,button')].filter(e=>!e.labels?.length&&!e.getAttribute('aria-label')&&!e.getAttribute('aria-labelledby')&&!e.textContent.trim()).length,emptySelects:[...document.querySelectorAll('select')].filter(e=>!e.options.length||!e.value).length,outside,overlaps,zeroGaps,outsideItems,overlapItems,gapItems,invalidParts,rawText:/undefined|null|NaN|\[object Object\]|\{\{|\}\}|TODO/.test(text),translationKey:/^\s*[a-z0-9_]+(\.[a-z0-9_]+)+\s*$/m.test(text),cls:performance.getEntriesByType('layout-shift').filter(e=>!e.hadRecentInput).reduce((n,e)=>n+e.value,0)}})())`
					layoutJSON, err := chromedp.Run(ctx, chromedp.Evaluate[string](layoutScript))
					if err != nil {
						t.Fatalf("inspect %s layout: %v", path, err)
					}
					if err := json.Unmarshal([]byte(layoutJSON), &layout); err != nil {
						t.Fatalf("decode %s layout: %v", path, err)
					}
					minimumTarget := 44
					if viewport[0] >= 768 {
						minimumTarget = 24
					}
					hitTargets, err := chromedp.Run(ctx, chromedp.Evaluate[int](`(()=>{const min=`+strconv.Itoa(minimumTarget)+`;return [...document.querySelectorAll('button,input:not([type=hidden]):not(.nav-checkbox),select,textarea,a[href],[role=switch],[role=radio],[role=tab],.nav-toggle,.nav-close')].filter(e=>{if(!e.getClientRects().length||e.disabled||e.matches('.skip-link:not(:focus)'))return false;const target=(e.matches('input[type=checkbox],input[type=radio]')&&e.closest('label'))||e,r=target.getBoundingClientRect();return r.width<min||r.height<min}).length})()`))
					if err != nil {
						t.Fatalf("inspect hit areas on %s: %v", path, err)
					}
					if viewport[0] == 375 && themeName == "dark" && direction == "ltr" {
						if _, err := chromedp.Run(ctx, chromedp.Evaluate[bool](`(()=>{const toggle=document.querySelector('#nav-toggle');if(!toggle)return false;toggle.checked=true;return true})()`)); err != nil {
							t.Fatalf("open mobile navigation on %s: %v", path, err)
						}
						if err := chromedp.Do(ctx, chromedp.Sleep(350*time.Millisecond)); err != nil {
							t.Fatalf("wait for mobile navigation on %s: %v", path, err)
						}
						drawer, err := chromedp.Run(ctx, chromedp.Evaluate[string](`(()=>{const panel=document.querySelector('#nav-panel'),header=[...document.querySelectorAll('#navigation a.nav-link')].map(a=>new URL(a.href).pathname).sort(),drawer=[...document.querySelectorAll('#nav-panel a.nav-link')].map(a=>new URL(a.href).pathname).sort();if(!panel)return JSON.stringify({missing:true});const rect=panel.getBoundingClientRect();return JSON.stringify({top:rect.top,bottom:rect.bottom,height:rect.height,viewport:innerHeight,visible:getComputedStyle(panel).visibility==='visible',header,drawer})})()`))
						if err != nil {
							t.Fatalf("inspect mobile navigation on %s: %v", path, err)
						}
						var drawerState struct {
							Top      float64  `json:"top"`
							Bottom   float64  `json:"bottom"`
							Height   float64  `json:"height"`
							Viewport float64  `json:"viewport"`
							Visible  bool     `json:"visible"`
							Missing  bool     `json:"missing"`
							Header   []string `json:"header"`
							Drawer   []string `json:"drawer"`
						}
						if err := json.Unmarshal([]byte(drawer), &drawerState); err != nil {
							t.Fatalf("decode mobile navigation on %s: %v", path, err)
						}
						if drawerState.Missing || !drawerState.Visible || drawerState.Top > 1 || drawerState.Bottom < drawerState.Viewport-1 || drawerState.Height < drawerState.Viewport-1 || strings.Join(drawerState.Header, "\n") != strings.Join(drawerState.Drawer, "\n") {
							t.Errorf("mobile drawer on %s must cover the viewport and list every navigation link: %+v", path, drawerState)
						}
						if _, err := chromedp.Run(ctx, chromedp.Evaluate[bool](`(()=>{const toggle=document.querySelector('#nav-toggle');if(!toggle)return false;toggle.checked=false;return true})()`)); err != nil {
							t.Fatalf("close mobile navigation on %s: %v", path, err)
						}
					}
					if layout.Width > layout.Inner || layout.Unlabeled > 0 || layout.EmptySelects > 0 || layout.Outside > 0 || layout.Overlaps > 0 || layout.ZeroGaps > 0 || layout.InvalidParts > 0 || layout.RawText || layout.TranslationKey || layout.CLS >= 0.1 || hitTargets > 0 {
						if hitTargets > 0 {
							hitTargetDetails, detailErr := chromedp.Run(ctx, chromedp.Evaluate[string](`(()=>{const min=`+strconv.Itoa(minimumTarget)+`;return JSON.stringify([...document.querySelectorAll('button,input:not([type=hidden]):not(.nav-checkbox),select,textarea,a[href],[role=switch],[role=radio],[role=tab],.nav-toggle,.nav-close')].filter(e=>{if(!e.getClientRects().length||e.disabled||e.matches('.skip-link:not(:focus)'))return false;const target=(e.matches('input[type=checkbox],input[type=radio]')&&e.closest('label'))||e,r=target.getBoundingClientRect();return r.width<min||r.height<min}).slice(0,8).map(e=>({tag:e.tagName,id:e.id,className:typeof e.className==='string'?e.className:'',href:e.getAttribute('href'),text:e.innerText.trim().slice(0,80),width:Math.round(e.getBoundingClientRect().width),height:Math.round(e.getBoundingClientRect().height)})))})()`))
							if detailErr != nil {
								hitTargetDetails = "diagnostics failed: " + detailErr.Error()
							}
							t.Errorf("%s at %dx%d (%s, %s): layout=%+v undersized hit areas=%d controls=%s", path, viewport[0], viewport[1], themeName, direction, layout, hitTargets, hitTargetDetails)
						} else {
							t.Errorf("%s at %dx%d (%s, %s): layout=%+v undersized hit areas=%d", path, viewport[0], viewport[1], themeName, direction, layout, hitTargets)
						}
					}
					if viewport[0] == 1280 {
						if _, err := chromedp.Run(ctx, chromedp.Evaluate[bool](`new Function(`+strconv.Quote(axeCoreScript)+`)();true`)); err != nil {
							t.Fatalf("inject pinned axe-core for %s: %v", path, err)
						}
						script := `axe.run(document,{runOnly:{type:'tag',values:['wcag2a','wcag2aa','wcag21a','wcag21aa','wcag22aa']}}).then(r=>JSON.stringify(r.violations.map(v=>({id:v.id,impact:v.impact,nodes:v.nodes.map(n=>n.target)}))))`
						axeJSON, err := chromedp.Run(ctx, chromedp.Evaluate[string](script, chromedp.EvalAwaitPromise))
						if err != nil {
							t.Fatalf("run axe-core on %s: %v", path, err)
						}
						if axeJSON != "[]" {
							colorState, colorErr := chromedp.Run(ctx, chromedp.Evaluate[string](`(()=>{const element=document.querySelector('.btn-primary[href]');if(!element)return '';const style=getComputedStyle(element),root=getComputedStyle(document.documentElement);return JSON.stringify({color:style.color,background:style.backgroundColor,primary:root.getPropertyValue('--color-primary').trim(),onPrimary:root.getPropertyValue('--color-on-primary').trim()})})()`))
							contrastDetails := ""
							if path == "/server/docs/swagger" {
								detailScript := `(()=>{const violations=JSON.parse(` + strconv.Quote(axeJSON) + `);return JSON.stringify(violations.flatMap(v=>v.nodes.flatMap(n=>n.target)).slice(0,8).map(selector=>{const element=document.querySelector(selector),ancestors=[];for(let current=element;current;current=current.parentElement){const style=getComputedStyle(current);ancestors.push({tag:current.tagName,className:typeof current.className==='string'?current.className:'',color:style.color,background:style.backgroundColor});}return{selector,ancestors};}))})()`
								contrastDetails, _ = chromedp.Run(ctx, chromedp.Evaluate[string](detailScript))
							}
							t.Errorf("axe-core violations on %s (%s, %s): %s; primary button colors=%s (%v); contrast details=%s", path, themeName, direction, axeJSON, colorState, colorErr, contrastDetails)
						}
					}
				}
			}
		}
	}
	for _, path := range pages {
		if err := chromedp.Do(ctx, chromedp.EmulateViewport(375, 812), chromedp.Navigate(baseURL(t)+path)); err != nil {
			t.Fatalf("render %s at 200%% text zoom: %v", path, err)
		}
		if _, err := chromedp.Run(ctx, chromedp.Evaluate[bool](`document.documentElement.style.fontSize='200%';true`)); err != nil {
			t.Fatalf("apply 200%% text zoom to %s: %v", path, err)
		}
		width, err := chromedp.Run(ctx, chromedp.Evaluate[int](`document.documentElement.scrollWidth`))
		if err != nil {
			t.Fatalf("measure 200%% text zoom on %s: %v", path, err)
		}
		if width > 375 {
			t.Errorf("%s overflows at 200%% text zoom: scrollWidth=%d", path, width)
		}
	}
	consoleMu.Lock()
	defer consoleMu.Unlock()
	if len(consoleIssues) > 0 {
		t.Errorf("browser console reported errors or warnings: %v", consoleIssues)
	}
}

func TestTier3AuthenticatedDebugPages(t *testing.T) {
	token := os.Getenv("E2E_OPERATOR_TOKEN")
	if token == "" {
		t.Fatal("E2E_OPERATOR_TOKEN must contain the test server operator token")
	}
	client := &http.Client{Timeout: 15 * time.Second}
	request, err := http.NewRequest(http.MethodGet, baseURL(t)+"/debug/error500", nil)
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Authorization", "Bearer "+token)
	request.Header.Set("Accept", "text/html")
	response, err := client.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, 2<<20))
	response.Body.Close()
	if err != nil {
		t.Fatal(err)
	}
	if response.StatusCode != http.StatusInternalServerError || !strings.Contains(string(body), "500") || !strings.Contains(string(body), "page-error") {
		t.Fatalf("authenticated error page returned %d or was not themed: %s", response.StatusCode, body)
	}
	ctx := browserContext(t)
	saveBrowserFailure(t, ctx)
	if _, err := chromedp.Call(ctx, network.SetExtraHTTPHeaders, network.SetExtraHTTPHeadersParams{Headers: network.Headers{"Authorization": "Bearer " + token}}); err != nil {
		t.Fatal(err)
	}
	if err := chromedp.Do(ctx, chromedp.Navigate(baseURL(t)+"/debug/error500"), chromedp.WaitReady("body")); err != nil {
		t.Fatal(err)
	}
	errorPage, err := chromedp.Run(ctx, chromedp.Evaluate[string](`JSON.stringify({heading:document.querySelector('#main-content h1')?.innerText||'',themed:!!document.querySelector('main.page-error')})`))
	if err != nil {
		t.Fatal(err)
	}
	var errorPageState struct {
		Heading string `json:"heading"`
		Themed  bool   `json:"themed"`
	}
	if err := json.Unmarshal([]byte(errorPage), &errorPageState); err != nil {
		t.Fatalf("decode browser error page state %q: %v", errorPage, err)
	}
	if !errorPageState.Themed || !strings.Contains(errorPageState.Heading, "500") {
		t.Fatalf("browser error page was not themed: %s", errorPage)
	}
	if _, err := chromedp.Call(ctx, network.SetExtraHTTPHeaders, network.SetExtraHTTPHeadersParams{}); err != nil {
		t.Fatal(err)
	}
	if _, err := chromedp.Call(ctx, network.SetExtraHTTPHeaders, network.SetExtraHTTPHeadersParams{Headers: network.Headers{"Authorization": "Bearer " + token}}); err != nil {
		t.Fatal(err)
	}
	if err := chromedp.Do(ctx, chromedp.Navigate(baseURL(t)+"/debug/components"), chromedp.WaitReady("body")); err != nil {
		t.Fatal(err)
	}
	gallery, err := chromedp.Run(ctx, chromedp.Evaluate[string](`document.body.innerText`))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(gallery, "Component gallery") || !strings.Contains(gallery, "Buttons") || !strings.Contains(gallery, "Selection controls") {
		t.Fatalf("component gallery omitted expected catalog sections: %s", gallery)
	}
	viewports := [][2]int{{375, 812}, {1280, 800}}
	for _, themeName := range []string{"dark", "light", "auto"} {
		for _, direction := range []string{"ltr", "rtl"} {
			for _, viewport := range viewports {
				if err := chromedp.Do(ctx, chromedp.EmulateViewport(int64(viewport[0]), int64(viewport[1])), chromedp.Navigate(baseURL(t)+"/debug/components")); err != nil {
					t.Fatalf("render component gallery at %dx%d (%s, %s): %v", viewport[0], viewport[1], themeName, direction, err)
				}
				setup := `document.documentElement.classList.remove('theme-dark','theme-light','theme-auto');document.documentElement.classList.add('theme-` + themeName + `');document.documentElement.lang='` + map[bool]string{true: "ar", false: "en"}[direction == "rtl"] + `';document.documentElement.dir='` + direction + `';document.body.style.setProperty('overflow-x','visible','important');document.documentElement.style.setProperty('overflow-x','visible','important');const c=document.querySelector('#gallery-indeterminate');if(c)c.indeterminate=true;const p=document.querySelector('#gallery-popover');if(p&&!p.matches(':popover-open'))p.showPopover();true`
				if _, err := chromedp.Run(ctx, chromedp.Evaluate[bool](setup)); err != nil {
					t.Fatalf("configure component gallery at %dx%d (%s, %s): %v", viewport[0], viewport[1], themeName, direction, err)
				}
				var layout struct {
					Width         int      `json:"width"`
					Inner         int      `json:"inner"`
					Outside       int      `json:"outside"`
					Unlabeled     int      `json:"unlabeled"`
					EmptySelect   int      `json:"emptySelect"`
					ZeroSized     []string `json:"zeroSized"`
					Indeterminate bool     `json:"indeterminate"`
					PopoverOpen   bool     `json:"popoverOpen"`
				}
				result, err := chromedp.Run(ctx, chromedp.Evaluate[string](`JSON.stringify((()=>{const visible=e=>{const s=getComputedStyle(e),r=e.getBoundingClientRect();return s.display!=='none'&&s.visibility!=='hidden'&&Number(s.opacity)!==0&&r.width>0&&r.height>0};const excluded=e=>e.closest('dialog[open],[popover]:popover-open,.toast-container,.cookie-banner,.site-banner,.nav-panel');const all=[...document.querySelectorAll('body *')];return{width:document.documentElement.scrollWidth,inner:innerWidth,outside:all.filter(e=>visible(e)&&!excluded(e)&&(e.getBoundingClientRect().left < -1||e.getBoundingClientRect().right > innerWidth+1)).length,unlabeled:[...document.querySelectorAll('input:not([type=hidden]),select,textarea,button')].filter(e=>!e.labels?.length&&!e.getAttribute('aria-label')&&!e.textContent.trim()).length,emptySelect:[...document.querySelectorAll('select')].filter(e=>!e.options.length||!e.value).length,zeroSized:[...document.querySelectorAll('#main-content .btn,#main-content .input,#main-content .badge,#main-content .tile,#main-content .icon,#main-content .toggle-track,#main-content .empty-state')].filter(e=>{const r=e.getBoundingClientRect();return !r.width||!r.height}).map(e=>e.tagName.toLowerCase()+'.'+String(e.className)+'#'+e.id+':'+e.textContent.trim()),indeterminate:!!document.querySelector('#gallery-indeterminate')?.indeterminate,popoverOpen:!!document.querySelector('#gallery-popover')?.matches(':popover-open')}})())`))
				if err != nil {
					t.Fatalf("inspect component gallery layout: %v", err)
				}
				if err := json.Unmarshal([]byte(result), &layout); err != nil {
					t.Fatalf("decode component gallery layout: %v", err)
				}
				if layout.Width > layout.Inner || layout.Outside > 0 || layout.Unlabeled > 0 || layout.EmptySelect > 0 || len(layout.ZeroSized) > 0 || !layout.Indeterminate || !layout.PopoverOpen {
					t.Errorf("component gallery at %dx%d (%s, %s): %+v", viewport[0], viewport[1], themeName, direction, layout)
				}
				expectedSmall := 44
				if viewport[0] >= 768 {
					expectedSmall = 32
				}
				sizes, err := chromedp.Run(ctx, chromedp.Evaluate[bool](`(()=>{const px=e=>Math.round(parseFloat(getComputedStyle(e).minBlockSize));const sm=document.querySelector('.btn-sm'),lg=document.querySelector('.btn-lg'),xl=document.querySelector('.btn-xl');return !!sm&&!!lg&&!!xl&&px(sm)===`+strconv.Itoa(expectedSmall)+`&&px(lg)===52&&px(xl)===60})()`))
				if err != nil {
					t.Fatalf("inspect component sizes at %dx%d: %v", viewport[0], viewport[1], err)
				}
				if !sizes {
					t.Errorf("button sizes do not match AI.md tokens at %dx%d", viewport[0], viewport[1])
				}
			}
		}
	}
	if _, err := chromedp.Call(ctx, network.SetExtraHTTPHeaders, network.SetExtraHTTPHeadersParams{}); err != nil {
		t.Fatal(err)
	}
}

func tokenManagementStatus(t *testing.T, token, method, path string) int {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, method, baseURL(t)+path, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := (&http.Client{Timeout: 15 * time.Second}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	return resp.StatusCode
}

func linkedTokenExpiry(t *testing.T, token, name string) time.Time {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, baseURL(t)+"/api/v1/server/preferences/tokens", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := (&http.Client{Timeout: 15 * time.Second}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("list linked tokens returned %d", resp.StatusCode)
	}
	var response struct {
		Data struct {
			Linked []struct {
				Name      string  `json:"name"`
				ExpiresAt *string `json:"expires_at"`
			} `json:"linked"`
		} `json:"data"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&response); err != nil {
		t.Fatal(err)
	}
	for _, linked := range response.Data.Linked {
		if linked.Name != name {
			continue
		}
		if linked.ExpiresAt == nil {
			t.Fatalf("linked token %q had no expiry", name)
		}
		expiry, err := time.Parse(time.RFC3339, *linked.ExpiresAt)
		if err != nil {
			t.Fatalf("parse linked token expiry %q: %v", *linked.ExpiresAt, err)
		}
		return expiry
	}
	t.Fatalf("linked token %q was not returned by the token API", name)
	return time.Time{}
}

func createLinkedToken(t *testing.T, primaryToken, name string) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	body, err := json.Marshal(map[string]string{"name": name, "expires": "30d"})
	if err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, baseURL(t)+"/api/v1/server/preferences/tokens", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+primaryToken)
	req.Header.Set("Content-Type", "application/json")
	resp, err := (&http.Client{Timeout: 15 * time.Second}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create sibling linked token returned %d", resp.StatusCode)
	}
	var response struct {
		Data struct {
			Token string `json:"linked_token"`
		} `json:"data"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&response); err != nil {
		t.Fatal(err)
	}
	if response.Data.Token == "" {
		t.Fatal("linked-token creation returned no token")
	}
	return response.Data.Token
}

func callMCP(t *testing.T, token string, wantStatus int) {
	t.Helper()
	message := map[string]any{
		"jsonrpc": "2.0", "id": 1, "method": "tools/call",
		"_meta":  map[string]string{"io.modelcontextprotocol/protocolVersion": "2026-07-28"},
		"params": map[string]any{"name": "get_city", "arguments": map[string]string{"id": "2643743"}},
	}
	body, err := json.Marshal(message)
	if err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequest(http.MethodPost, baseURL(t)+"/api/v1/server/mcp", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("MCP-Protocol-Version", "2026-07-28")
	req.Header.Set("Mcp-Method", "tools/call")
	req.Header.Set("Mcp-Name", "get_city")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != wantStatus {
		t.Errorf("MCP tools/call returned %d, want %d", resp.StatusCode, wantStatus)
	}
	if wantStatus == http.StatusOK {
		data, readErr := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		if readErr != nil {
			t.Fatal(readErr)
		}
		if !bytes.Contains(data, []byte("London")) {
			t.Error("MCP get_city did not return the expected city record")
		}
	}
}

func TestTier3OwnerTokenBrowserLifecycle(t *testing.T) {
	ctx := browserContext(t)
	saveBrowserFailure(t, ctx)
	if err := chromedp.Do(ctx, chromedp.Navigate(baseURL(t)+"/server/preferences/tokens")); err != nil {
		t.Fatal(err)
	}
	consentVisible, err := chromedp.Run(ctx, chromedp.Evaluate[bool](`!!document.querySelector('.cookie-banner')`))
	if err != nil {
		t.Fatal(err)
	}
	if consentVisible {
		if err := chromedp.Do(ctx, chromedp.Click(chromedp.CSS(".cookie-banner .btn-decline")), chromedp.WaitNotPresent(chromedp.CSS(".cookie-banner"))); err != nil {
			t.Fatalf("dismiss cookie consent before token management: %v", err)
		}
		if err := chromedp.Do(ctx, chromedp.Navigate(baseURL(t)+"/server/preferences/tokens")); err != nil {
			t.Fatal(err)
		}
	}
	csrfState, err := chromedp.Run(ctx, chromedp.Evaluate[string](`(() => { const input = document.querySelector("form[action='/server/preferences/token/create'] input[name=csrf_token]"); const cookie = document.cookie.split(";").map(value => value.trim()).find(value => value.startsWith("csrf_token=")); return JSON.stringify({input:Boolean(input),cookie:Boolean(cookie),equal:Boolean(input && cookie && input.value === decodeURIComponent(cookie.slice("csrf_token=".length)))}); })()`))
	if err != nil || csrfState != `{"input":true,"cookie":true,"equal":true}` {
		t.Fatalf("token page CSRF form token does not match its browser cookie: %s, %v", csrfState, err)
	}
	if err := chromedp.Do(ctx,
		chromedp.Click(chromedp.CSS("form[action='/server/preferences/token/create'] button[type=submit]")),
		chromedp.WaitVisible(chromedp.CSS("#primary-token-title")),
	); err != nil {
		t.Fatal(err)
	}
	page, err := chromedp.Run(ctx, chromedp.OuterHTML(chromedp.CSS("html")))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(page, `id="primary-token-title"`) {
		t.Fatal("primary token creation did not render the issued token")
	}
	tokenPattern := regexp.MustCompile(`own_[A-Za-z0-9]{32}`)
	primaryMatch := tokenPattern.FindString(page)
	if primaryMatch == "" {
		t.Fatal("primary token was not shown once after browser issuance")
	}
	if status := tokenManagementStatus(t, primaryMatch, http.MethodPost, "/api/v1/server/preferences/tokens/primary"); status != http.StatusConflict {
		t.Errorf("issuing a second primary token with a valid owner token returned %d, want 409", status)
	}
	checkToken := func(token string, want int) {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		req, reqErr := http.NewRequestWithContext(ctx, http.MethodGet, baseURL(t)+"/api/v1/server/auth/check", nil)
		if reqErr != nil {
			t.Fatal(reqErr)
		}
		req.Header.Set("Authorization", "Bearer "+token)
		resp, reqErr := (&http.Client{Timeout: 15 * time.Second}).Do(req)
		if reqErr != nil {
			t.Fatal(reqErr)
		}
		resp.Body.Close()
		if resp.StatusCode != want {
			t.Errorf("owner token auth check returned %d, want %d", resp.StatusCode, want)
		}
	}
	linkedFormState, err := chromedp.Run(ctx, chromedp.Evaluate[string](`JSON.stringify([!!document.querySelector('#linked-name'),!!document.querySelector('#linked-expiry'),!!document.querySelector('#main-content form[action="/server/preferences/tokens"] button[type="submit"]')])`))
	if err != nil || linkedFormState != `[true,true,true]` {
		t.Fatalf("linked token form controls are missing after primary token creation: %s, %v", linkedFormState, err)
	}

	if err := chromedp.Do(ctx,
		chromedp.SetValue(chromedp.CSS("#linked-name"), "e2e-client"),
		chromedp.SetValue(chromedp.CSS("#linked-expiry"), "30d"),
		chromedp.Click(chromedp.CSS("#main-content form[action='/server/preferences/tokens'] button[type=submit]")),
		chromedp.WaitVisible(chromedp.CSS(`.section-card[id^="token-"]`)),
	); err != nil {
		t.Fatal(err)
	}
	linkedRevealAction, err := chromedp.Run(ctx, chromedp.Evaluate[string](`document.querySelector('.section-card[id^="token-"] form[action*="/reveal"]').getAttribute('action')`))
	if err != nil || linkedRevealAction == "" {
		t.Fatalf("could not find linked token reveal form: %v", err)
	}
	if err := chromedp.Do(ctx,
		chromedp.Submit(chromedp.CSS("form[action='"+linkedRevealAction+"']")),
		chromedp.WaitVisible(chromedp.CSS(`.section-card[id^="token-"] .copy-value`)),
	); err != nil {
		t.Fatal(err)
	}
	linkedRaw, err := chromedp.Run(ctx, chromedp.Evaluate[string](`document.querySelector('.section-card[id^="token-"] .copy-value').textContent.trim()`))
	if err != nil || !tokenPattern.MatchString(linkedRaw) {
		t.Fatalf("linked token reveal did not show a valid token: %v", err)
	}
	if !strings.Contains(linkedRaw, "own_") {
		t.Fatal("linked token value was not revealed")
	}
	if status := tokenManagementStatus(t, linkedRaw, http.MethodGet, "/api/v1/server/preferences/tokens"); status != http.StatusForbidden {
		t.Errorf("linked token management request returned %d, want 403", status)
	}
	for _, request := range []struct{ method, path string }{
		{http.MethodPost, "/api/v1/server/preferences/tokens"},
		{http.MethodPost, "/api/v1/server/preferences/tokens/primary"},
		{http.MethodPost, "/api/v1/server/preferences/tokens/primary/reveal"},
		{http.MethodPost, "/api/v1/server/preferences/tokens/primary/rotate"},
		{http.MethodPost, "/api/v1/server/preferences/tokens/1/reveal"},
		{http.MethodPost, "/api/v1/server/preferences/tokens/1/rotate"},
		{http.MethodPatch, "/api/v1/server/preferences/tokens/1"},
		{http.MethodDelete, "/api/v1/server/preferences/tokens/1"},
	} {
		if status := tokenManagementStatus(t, linkedRaw, request.method, request.path); status != http.StatusForbidden {
			t.Errorf("linked token %s %s returned %d, want 403", request.method, request.path, status)
		}
	}
	if err := chromedp.Do(ctx, chromedp.Navigate(baseURL(t)+"/server/preferences/tokens")); err != nil {
		t.Fatal(err)
	}
	page, err = chromedp.Run(ctx, chromedp.OuterHTML(chromedp.CSS("html")))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(page, linkedRaw) {
		t.Error("linked token remained visible after navigating away from its reveal response")
	}
	callMCP(t, "", http.StatusUnauthorized)
	callMCP(t, primaryMatch, http.StatusOK)
	callMCP(t, linkedRaw, http.StatusOK)

	linkedIDAction, err := chromedp.Run(ctx, chromedp.Evaluate[string](`document.querySelector('.section-card[id^="token-"] form[action*="/update"]').getAttribute('action')`))
	if err != nil || linkedIDAction == "" {
		t.Fatalf("could not find linked token update form: %v", err)
	}
	openLinkedEditForm := func() {
		t.Helper()
		opened, openErr := chromedp.Run(ctx, chromedp.Evaluate[bool](`(() => { const details = document.querySelector('form[action="`+linkedIDAction+`"]').closest('details'); details.open = true; return details.open; })()`))
		if openErr != nil || !opened {
			t.Fatalf("could not open linked token edit form: %v", openErr)
		}
	}
	openLinkedEditForm()
	if err := chromedp.Do(ctx,
		chromedp.SetValue(chromedp.CSS(`.section-card[id^="token-"] form[action='`+linkedIDAction+`'] input[name=name]`), "e2e-renamed"),
		chromedp.Submit(chromedp.CSS("form[action='"+linkedIDAction+"']")),
		chromedp.WaitVisible(chromedp.CSS(`.section-card[id^="token-"] h3`)),
	); err != nil {
		t.Fatal(err)
	}
	renderedName, err := chromedp.Run(ctx, chromedp.Poll[string](`document.querySelector('.section-card[id^="token-"] h3')?.textContent || ''`, chromedp.WithPollingTimeout(15*time.Second)))
	if err != nil || strings.TrimSpace(renderedName) != "e2e-renamed" {
		t.Fatalf("linked token rename did not render: name=%q, error=%v", renderedName, err)
	}
	openLinkedEditForm()
	if err := chromedp.Do(ctx,
		chromedp.SetValue(chromedp.CSS(`.section-card[id^="token-"] form[action='`+linkedIDAction+`'] select[name=expiry]`), "7d"),
		chromedp.Submit(chromedp.CSS("form[action='"+linkedIDAction+"']")),
	); err != nil {
		t.Fatal(err)
	}
	expiry := linkedTokenExpiry(t, primaryMatch, "e2e-renamed")
	if remaining := time.Until(expiry); remaining < 6*24*time.Hour || remaining > 8*24*time.Hour {
		t.Errorf("linked token expiry was not updated to seven days: %s remaining", remaining)
	}
	siblingToken := createLinkedToken(t, primaryMatch, "e2e-sibling")
	linkedRotateAction := strings.TrimSuffix(linkedIDAction, "/update") + "/rotate"
	if err := chromedp.Do(ctx, chromedp.Navigate(baseURL(t)+"/server/preferences/tokens")); err != nil {
		t.Fatal(err)
	}
	if _, err := chromedp.Run(ctx, chromedp.Poll[string](`document.querySelector('form[action="`+linkedRotateAction+`"]')?.getAttribute('action') || ''`, chromedp.WithPollingTimeout(15*time.Second))); err != nil {
		t.Fatalf("could not find linked token rotation form: %v", err)
	}
	if err := chromedp.Do(ctx, chromedp.Submit(chromedp.CSS("form[action='"+linkedRotateAction+"']"))); err != nil {
		t.Fatal(err)
	}
	rotatedLinked, err := chromedp.Run(ctx, chromedp.Poll[string](`(() => { const raw=document.querySelector('form[action="`+linkedRotateAction+`"]')?.closest('article')?.querySelector('.copy-value')?.textContent.trim() || ''; return raw.startsWith('own_') && !raw.includes('•') && raw !== `+strconv.Quote(linkedRaw)+` ? raw : ''; })()`, chromedp.WithPollingTimeout(15*time.Second)))
	if err != nil {
		t.Fatalf("linked token rotation did not render a new token: %v", err)
	}
	if rotatedLinked == "" || rotatedLinked == linkedRaw {
		t.Fatal("linked rotation did not issue a new token")
	}
	checkToken(primaryMatch, http.StatusOK)
	checkToken(linkedRaw, http.StatusUnauthorized)
	checkToken(rotatedLinked, http.StatusOK)
	checkToken(siblingToken, http.StatusOK)
	linkedRaw = rotatedLinked

	primaryRotateAction, err := chromedp.Run(ctx, chromedp.Evaluate[string](`document.querySelector('form[action$="/token/rotate"]').getAttribute('action')`))
	if err != nil || primaryRotateAction == "" {
		t.Fatalf("could not find primary rotation form: %v", err)
	}
	if err := chromedp.Do(ctx, chromedp.Submit(chromedp.CSS("form[action='"+primaryRotateAction+"']"))); err != nil {
		t.Fatal(err)
	}
	if err := chromedp.Do(ctx, chromedp.WaitVisible(chromedp.CSS("#primary .copy-btn"))); err != nil {
		t.Fatal(err)
	}
	page, err = chromedp.Run(ctx, chromedp.OuterHTML(chromedp.CSS("html")))
	if err != nil {
		t.Fatal(err)
	}
	rotated := tokenPattern.FindString(page)
	if rotated == "" || rotated == primaryMatch {
		t.Fatal("primary rotation did not issue a new token")
	}
	checkToken(primaryMatch, http.StatusUnauthorized)
	checkToken(rotated, http.StatusOK)
	checkToken(linkedRaw, http.StatusOK)
	checkToken(siblingToken, http.StatusOK)
	revokeAction := strings.TrimSuffix(linkedRotateAction, "/rotate") + "/revoke"
	if err := chromedp.Do(ctx, chromedp.Submit(chromedp.CSS("form[action='"+revokeAction+"']"))); err != nil {
		t.Fatal(err)
	}
	if err := chromedp.Do(ctx, chromedp.Sleep(250*time.Millisecond)); err != nil {
		t.Fatal(err)
	}
	checkToken(linkedRaw, http.StatusUnauthorized)
	checkToken(siblingToken, http.StatusOK)

	newContext := browserContext(t)
	if _, err := chromedp.Call(newContext, network.ClearBrowserCookies, cdp.Empty{}); err != nil {
		t.Fatal(err)
	}
	if err := chromedp.Do(newContext,
		chromedp.Navigate(baseURL(t)+"/server/preferences/tokens"),
		chromedp.SetValue(chromedp.CSS("#owner-token"), rotated),
		chromedp.Submit(chromedp.CSS("form[action='/server/preferences/token/restore']")),
		chromedp.WaitVisible(chromedp.CSS("#primary-token-title")),
	); err != nil {
		t.Fatal(err)
	}
	page, err = chromedp.Run(newContext, chromedp.OuterHTML(chromedp.CSS("html")))
	if err != nil || !strings.Contains(page, "primary-token-title") {
		t.Fatalf("restoring a token in a fresh browser did not restore owner management: %v", err)
	}
	if err := chromedp.Do(newContext,
		chromedp.Click(chromedp.CSS(`button[popovertarget="revoke-primary"]`)),
		chromedp.SetValue(chromedp.CSS("#revoke-primary-confirm"), rotated[len(rotated)-4:]),
		chromedp.Submit(chromedp.CSS("#revoke-primary form")),
		chromedp.WaitVisible(chromedp.CSS("#create-primary-title")),
	); err != nil {
		t.Fatal(err)
	}
	checkToken(rotated, http.StatusUnauthorized)
}

func TestTier3InternalPageCrawl(t *testing.T) {
	ctx := browserContext(t)
	saveBrowserFailure(t, ctx)
	base, err := url.Parse(baseURL(t))
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var failedRequests []string
	requestURLs := make(map[network.RequestID]string)
	var consoleErrors []string
	if err := chromedp.Listen(ctx, func(event any) {
		mu.Lock()
		defer mu.Unlock()
		switch e := event.(type) {
		case *network.EventRequestWillBeSent:
			requestURLs[e.RequestID] = e.Request.URL
		case *network.EventLoadingFailed:
			if !e.Canceled {
				requestURL, parseErr := url.Parse(requestURLs[e.RequestID])
				if parseErr == nil && requestURL.Host == base.Host {
					failedRequests = append(failedRequests, fmt.Sprintf("%s %s: %s", e.Type, requestURL.Path, e.ErrorText))
				}
			}
		case *runtime.EventExceptionThrown:
			consoleErrors = append(consoleErrors, e.ExceptionDetails.Text)
		case *runtime.EventConsoleAPICalled:
			if e.Type == runtime.ConsoleAPICalledTypeError {
				consoleErrors = append(consoleErrors, "console.error")
			}
		}
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := chromedp.Call(ctx, network.Enable, network.EnableParams{}); err != nil {
		t.Fatal(err)
	}
	queue := []string{"/"}
	visited := make(map[string]bool)
	for len(queue) > 0 && len(visited) < 100 {
		path := queue[0]
		queue = queue[1:]
		if visited[path] {
			continue
		}
		visited[path] = true
		client := &http.Client{Timeout: 15 * time.Second}
		response, requestErr := client.Get(baseURL(t) + path)
		if requestErr != nil {
			t.Errorf("request %s: %v", path, requestErr)
			continue
		}
		response.Body.Close()
		if response.StatusCode < 200 || response.StatusCode >= 400 {
			t.Errorf("internal route %s returned %d", path, response.StatusCode)
			continue
		}
		if err := chromedp.Do(ctx, chromedp.Navigate(baseURL(t)+path), chromedp.WaitReady(chromedp.CSS("body"))); err != nil {
			t.Errorf("navigate %s: %v", path, err)
			continue
		}
		assets, assetErr := chromedp.Run(ctx, chromedp.Evaluate[[]string](`Array.from(document.querySelectorAll('link[rel="stylesheet"],script[src],img[src],source[src]')).map(a => a.href || a.src)`))
		if assetErr != nil {
			t.Errorf("collect assets from %s: %v", path, assetErr)
		} else {
			for _, asset := range assets {
				assetURL, parseErr := url.Parse(asset)
				if parseErr != nil || assetURL.Host != base.Host {
					continue
				}
				assetResponse, assetRequestErr := (&http.Client{Timeout: 15 * time.Second}).Get(asset)
				if assetRequestErr != nil {
					t.Errorf("asset %s: %v", assetURL.Path, assetRequestErr)
					continue
				}
				assetResponse.Body.Close()
				if assetResponse.StatusCode != http.StatusOK {
					t.Errorf("asset %s returned %d", assetURL.Path, assetResponse.StatusCode)
				}
			}
		}
		links, err := chromedp.Run(ctx, chromedp.Evaluate[[]string](`Array.from(document.querySelectorAll('a[href]')).map(a => a.href)`))
		if err != nil {
			t.Errorf("collect links from %s: %v", path, err)
			continue
		}
		for _, link := range links {
			parsed, parseErr := url.Parse(link)
			if parseErr != nil || parsed.Host != base.Host || parsed.Scheme != base.Scheme {
				continue
			}
			next := parsed.EscapedPath()
			if parsed.RawQuery != "" {
				next += "?" + parsed.RawQuery
			}
			if !visited[next] {
				queue = append(queue, next)
			}
		}
	}
	if len(visited) < 10 {
		t.Errorf("internal page crawl reached only %d routes", len(visited))
	}
	mu.Lock()
	defer mu.Unlock()
	if len(failedRequests) != 0 {
		t.Errorf("browser requests failed while crawling pages: %v", failedRequests)
	}
	if len(consoleErrors) != 0 {
		t.Errorf("browser JavaScript errors while crawling pages: %v", consoleErrors)
	}
}

func TestZZTier2NoJavaScriptSearchAndCoordinates(t *testing.T) {
	ctx := browserContext(t)
	saveBrowserFailure(t, ctx)
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	if _, err := chromedp.Call(ctx, emulation.SetScriptExecutionDisabled, emulation.SetScriptExecutionDisabledParams{Value: true}); err != nil {
		t.Fatal(err)
	}
	if err := chromedp.Do(ctx, chromedp.Navigate(baseURL(t)+"/search?q=London&country=GB")); err != nil {
		t.Fatal(err)
	}
	code, page := getPage(t, "/search?q=London&country=GB")
	if code != http.StatusOK {
		t.Fatalf("search page returned %d without JavaScript", code)
	}
	if !strings.Contains(page, "London") {
		t.Fatal("search results did not render London in a browser without JavaScript")
	}
	if err := chromedp.Do(ctx, chromedp.Navigate(baseURL(t)+"/coordinates?lat=51.5072&lon=-0.1276&radius=25")); err != nil {
		t.Fatal(err)
	}
	code, page = getPage(t, "/coordinates?lat=51.5072&lon=-0.1276&radius=25")
	if code != http.StatusOK {
		t.Fatalf("coordinate page returned %d without JavaScript", code)
	}
	if !strings.Contains(page, "London") {
		t.Fatal("coordinate results did not render nearby cities in a browser without JavaScript")
	}
	if err := chromedp.Do(ctx, chromedp.Navigate(baseURL(t)+"/search?type=zip&q=10001")); err != nil {
		t.Fatal(err)
	}
	code, page = getPage(t, "/search?type=zip&q=10001")
	if code != http.StatusOK {
		t.Fatalf("ZIP search page returned %d without JavaScript", code)
	}
	if !strings.Contains(page, "10001") || !strings.Contains(page, "New York") {
		t.Fatal("native ZIP lookup did not render its real result without JavaScript")
	}
	if err := chromedp.Do(ctx, chromedp.Navigate(baseURL(t)+"/search?q=x")); err != nil {
		t.Fatal(err)
	}
	code, page = getPage(t, "/search?q=x")
	if code != http.StatusBadRequest {
		t.Fatalf("invalid search page returned %d without JavaScript", code)
	}
	if !strings.Contains(page, "alert-error") {
		t.Fatal("invalid search did not render its validation error without JavaScript")
	}
	if err := chromedp.Do(ctx, chromedp.Navigate(baseURL(t)+"/server/preferences")); err != nil {
		t.Fatal(err)
	}
	code, page = getPage(t, "/server/preferences")
	if code != http.StatusOK || !strings.Contains(page, `name="csrf_token"`) {
		t.Fatalf("no-JavaScript preference page did not include its CSRF token field: status %d", code)
	}
	request, err := http.NewRequest(http.MethodPost, baseURL(t)+"/server/preferences", strings.NewReader("theme=light"))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	response, err := (&http.Client{Timeout: 15 * time.Second}).Do(request)
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != http.StatusForbidden {
		t.Errorf("preference form without CSRF returned %d, want 403", response.StatusCode)
	}
}
