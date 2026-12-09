// Copyright 2025 Google LLC
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package server

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os/exec"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/go-goquery/goquery"
)

// TestWebEndpoint tests the routes defined in webRouter mounted under /ui.
func TestWebEndpoint(t *testing.T) {
	mainRouter := chi.NewRouter()
	webR, err := webRouter()
	if err != nil {
		t.Fatalf("Failed to create webRouter: %v", err)
	}
	mainRouter.Mount("/ui", webR)

	ts := httptest.NewServer(mainRouter)
	defer ts.Close()

	testCases := []struct {
		name            string
		path            string
		wantStatus      int
		wantContentType string
		wantPageTitle   string
		hostsMCPApp     bool
	}{
		{
			name:            "web index page",
			path:            "/ui",
			wantStatus:      http.StatusOK,
			wantContentType: "text/html",
			wantPageTitle:   "Toolbox UI",
		},
		{
			name:            "web index page with trailing slash",
			path:            "/ui/",
			wantStatus:      http.StatusOK,
			wantContentType: "text/html",
			wantPageTitle:   "Toolbox UI",
		},
		{
			name:            "web tools page",
			path:            "/ui/tools",
			wantStatus:      http.StatusOK,
			wantContentType: "text/html",
			wantPageTitle:   "Tools View",
			hostsMCPApp:     true,
		},
		{
			name:            "web tools page with trailing slash",
			path:            "/ui/tools/",
			wantStatus:      http.StatusOK,
			wantContentType: "text/html",
			wantPageTitle:   "Tools View",
			hostsMCPApp:     true,
		},
		{
			name:            "web toolsets page",
			path:            "/ui/toolsets",
			wantStatus:      http.StatusOK,
			wantContentType: "text/html",
			wantPageTitle:   "Toolsets View",
			hostsMCPApp:     true,
		},
		{
			name:            "web toolsets page with trailing slash",
			path:            "/ui/toolsets/",
			wantStatus:      http.StatusOK,
			wantContentType: "text/html",
			wantPageTitle:   "Toolsets View",
			hostsMCPApp:     true,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			reqURL := ts.URL + tc.path
			req, err := http.NewRequest(http.MethodGet, reqURL, nil)
			if err != nil {
				t.Fatalf("Failed to create request: %v", err)
			}

			client := ts.Client()
			resp, err := client.Do(req)
			if err != nil {
				t.Fatalf("Failed to send request: %v", err)
			}
			defer resp.Body.Close()

			if resp.StatusCode != tc.wantStatus {
				body, _ := io.ReadAll(resp.Body)
				t.Fatalf("Unexpected status code for %s: got %d, want %d, body: %s", tc.path, resp.StatusCode, tc.wantStatus, string(body))
			}

			contentType := resp.Header.Get("Content-Type")
			if !strings.HasPrefix(contentType, tc.wantContentType) {
				t.Errorf("Unexpected Content-Type header for %s: got %s, want prefix %s", tc.path, contentType, tc.wantContentType)
			}

			verifyUISecurityHeaders(t, tc.path, resp.Header, tc.hostsMCPApp)

			body, err := io.ReadAll(resp.Body)
			if err != nil {
				t.Fatalf("Failed to read response body: %v", err)
			}

			doc, err := goquery.NewDocumentFromReader(strings.NewReader(string(body)))
			if err != nil {
				t.Fatalf("Failed to parse HTML: %v", err)
			}

			if inlineScripts := doc.Find("script:not([src])").Length(); inlineScripts != 0 {
				t.Errorf("Expected 0 inline <script> tags on %s, got %d", tc.path, inlineScripts)
			}

			gotPageTitle := doc.Find("title").Text()
			if gotPageTitle != tc.wantPageTitle {
				t.Errorf("Unexpected page title for %s: got %q, want %q", tc.path, gotPageTitle, tc.wantPageTitle)
			}

			pageURL := resp.Request.URL
			verifyLinkedResources(t, ts, pageURL, doc)
		})
	}
}

func verifyUISecurityHeaders(t *testing.T, path string, h http.Header, hostsMCPApp bool) {
	t.Helper()

	if got := h.Get("X-Frame-Options"); got != "DENY" {
		t.Errorf("Unexpected X-Frame-Options header for %s: got %q, want %q", path, got, "DENY")
	}
	if got := h.Get("X-Content-Type-Options"); got != "nosniff" {
		t.Errorf("Unexpected X-Content-Type-Options header for %s: got %q, want %q", path, got, "nosniff")
	}
	if got := h.Get("Referrer-Policy"); got != "no-referrer" {
		t.Errorf("Unexpected Referrer-Policy header for %s: got %q, want %q", path, got, "no-referrer")
	}

	csp := h.Get("Content-Security-Policy")
	if csp == "" {
		t.Fatalf("Missing Content-Security-Policy header for %s", path)
	}
	for _, want := range []string{
		"object-src 'none'",
		"frame-ancestors 'none'",
	} {
		if !strings.Contains(csp, want) {
			t.Errorf("Content-Security-Policy for %s missing %q: %s", path, want, csp)
		}
	}
	if hostsMCPApp {
		// /ui/tools and /ui/toolsets render MCP Apps via iframe.srcdoc, which inherits
		// parent fetch directives; ensure no fetch directives restrict child srcdoc frames.
		for _, forbid := range []string{"default-src", "script-src", "connect-src", "frame-src"} {
			if strings.Contains(csp, forbid) {
				t.Errorf("Content-Security-Policy for MCP App host %s must not set %q (breaks iframe.srcdoc): %s", path, forbid, csp)
			}
		}
		return
	}
	for _, want := range []string{
		"default-src 'self'",
		"base-uri 'self'",
	} {
		if !strings.Contains(csp, want) {
			t.Errorf("Content-Security-Policy for %s missing %q: %s", path, want, csp)
		}
	}
	for _, directive := range strings.Split(csp, ";") {
		trimmed := strings.TrimSpace(directive)
		if strings.HasPrefix(trimmed, "script-src ") {
			if strings.Contains(trimmed, "'unsafe-inline'") || strings.Contains(trimmed, "'unsafe-eval'") {
				t.Errorf("script-src for %s must not allow unsafe-inline or unsafe-eval: %s", path, trimmed)
			}
		}
	}
}

// verifyLinkedResources checks that resources linked in the HTML are served correctly.
func verifyLinkedResources(t *testing.T, ts *httptest.Server, pageURL *url.URL, doc *goquery.Document) {
	t.Helper()

	allowedExternalResources := map[string]map[string]bool{
		"script": {
			"https://accounts.google.com/gsi/client": true,
		},
		"stylesheet": {
			"https://fonts.googleapis.com/icon?family=Material+Icons": true,
		},
	}

	selectors := map[string]string{
		"stylesheet": "link[rel=stylesheet]",
		"script":     "script[src]",
	}

	attrMap := map[string]string{
		"stylesheet": "href",
		"script":     "src",
	}

	foundResource := false
	for resourceType, selector := range selectors {
		doc.Find(selector).Each(func(i int, s *goquery.Selection) {
			foundResource = true
			attrName := attrMap[resourceType]
			resourcePath, exists := s.Attr(attrName)
			if !exists || resourcePath == "" {
				t.Errorf("Resource element %s is missing attribute %s on page %s", selector, attrName, pageURL.String())
				return
			}

			// Resolve the URL relative to the page URL
			resURL, err := url.Parse(resourcePath)
			if err != nil {
				t.Errorf("Failed to parse resource path %q on page %s: %v", resourcePath, pageURL.String(), err)
				return
			}
			absoluteResourceURL := pageURL.ResolveReference(resURL)

			// Only allow explicitly approved external resources
			if absoluteResourceURL.Host != pageURL.Host {
				if !allowedExternalResources[resourceType][absoluteResourceURL.String()] {
					t.Errorf("Unexpected external %s resource %s on page %s", resourceType, absoluteResourceURL.String(), pageURL.String())
				}
				return
			}

			resp, err := ts.Client().Get(absoluteResourceURL.String())
			if err != nil {
				t.Errorf("Failed to GET %s resource %s: %v", resourceType, absoluteResourceURL.String(), err)
				return
			}
			defer resp.Body.Close()

			if resp.StatusCode != http.StatusOK {
				t.Errorf("Resource %s %s: expected status OK (200), but got %d", resourceType, absoluteResourceURL.String(), resp.StatusCode)
			}
		})
	}

	if !foundResource {
		t.Logf("No stylesheet or script resources found to check on page %s", pageURL.String())
	}
}

// TestWebStaticAssetsContent verifies that the UI static assets contain the
// expected collapsible navbar, scrollable pre-wrap description, and resizable
// column rules and handlers.
func TestWebStaticAssetsContent(t *testing.T) {
	mainRouter := chi.NewRouter()
	webR, err := webRouter()
	if err != nil {
		t.Fatalf("Failed to create webRouter: %v", err)
	}
	mainRouter.Mount("/ui", webR)

	ts := httptest.NewServer(mainRouter)
	defer ts.Close()

	testCases := []struct {
		name            string
		path            string
		wantSubstrings  []string
		forbidSubstring []string
	}{
		{
			name: "style.css contains collapsible nav, 50% tool-info column, pre-wrap scrollable description, and resize handles",
			path: "/ui/css/style.css",
			wantSubstrings: []string{
				"&.collapsed",
				".nav-toggle-btn",
				"width: calc(50% - 10px);",
				".tool-description",
				"white-space: pre-wrap;",
				"overflow-y: auto;",
				".col-resize-right",
				".col-resize-bottom",
				".col-resize-corner",
				"cursor: ew-resize;",
				"cursor: ns-resize;",
				"cursor: nwse-resize;",
			},
		},
		{
			name: "navbar.js contains collapsible sidebar toggle and safe DOM rendering",
			path: "/ui/js/navbar.js",
			wantSubstrings: []string{
				"toolbox-left-nav-collapsed",
				"nav-toggle-btn",
				"classList.toggle('collapsed'",
				"aria-expanded",
				"replaceChildren",
			},
			forbidSubstring: []string{
				"innerHTML",
			},
		},
		{
			name: "toolDisplay.js contains right, bottom, and corner resize handlers and safe textContent rendering",
			path: "/ui/js/toolDisplay.js",
			wantSubstrings: []string{
				"attachToolInfoResizeHandles",
				"col-resize-right",
				"col-resize-bottom",
				"col-resize-corner",
				"ew-resize",
				"ns-resize",
				"nwse-resize",
				"nameParagraph.textContent = tool.name;",
				"descParagraph.textContent = tool.description;",
			},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			resp, err := ts.Client().Get(ts.URL + tc.path)
			if err != nil {
				t.Fatalf("Failed to GET %s: %v", tc.path, err)
			}
			defer resp.Body.Close()

			if resp.StatusCode != http.StatusOK {
				t.Fatalf("Expected status 200 for %s, got %d", tc.path, resp.StatusCode)
			}

			bodyBytes, err := io.ReadAll(resp.Body)
			if err != nil {
				t.Fatalf("Failed to read body for %s: %v", tc.path, err)
			}
			body := string(bodyBytes)

			for _, want := range tc.wantSubstrings {
				if !strings.Contains(body, want) {
					t.Errorf("%s missing expected substring %q", tc.path, want)
				}
			}
			for _, forbid := range tc.forbidSubstring {
				if strings.Contains(body, forbid) {
					t.Errorf("%s contains forbidden substring %q", tc.path, forbid)
				}
			}
		})
	}
}

func TestServeHTML_NotFound(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/ui/nonexistent", nil)
	rec := httptest.NewRecorder()

	serveHTML(rec, req, "static/does-not-exist.html", uiContentSecurityPolicy)

	if rec.Code != http.StatusNotFound {
		t.Errorf("Expected status %d, got %d", http.StatusNotFound, rec.Code)
	}
}

func TestWebUiConstructCspAndInjectCspIntoHtml(t *testing.T) {
	nodePath, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node not installed")
	}

	nodeVerifier := `
const fs = require('fs'), vm = require('vm');
const src = fs.readFileSync('static/js/toolDisplay.js', 'utf8');
const start = src.indexOf('function sanitizeCspOrigin(');
const end = src.indexOf('async function loadAppResource(');
if (start === -1 || end === -1 || start >= end) {
  throw new Error('Failed to locate CSP helpers in toolDisplay.js');
}
const snippet = src.slice(start, end);

// 1. Test constructCsp and fallback injectCspIntoHtml without DOMParser.
const fallbackSandbox = { URL };
vm.runInNewContext(snippet, fallbackSandbox);

const injectedCsp = fallbackSandbox.constructCsp({
  connectDomains: [
    'https://api.example.com',
    'https://api.example.com:8443',
    "https://example.com/; script-src 'unsafe-inline'",
    'https://example.com/path',
    'https://user:pass@example.com',
    'https://example.com?q=1',
    'https://example.com#frag',
    'https://example.com,https://evil.test',
    'https://example.com%3b',
    'javascript:alert(1)'
  ],
  resourceDomains: [
    'https://cdn.example.com/',
    'https://*.example.com',
    'https://*',
    'http://*',
    'https://*.com',
    'https://*.*.example.com',
    'https://foo*.example.com',
    'https://*.example.com.',
    'ftp://bad.test'
  ],
  frameDomains: ["https://evil.test/; object-src 'self'"],
  baseUriDomains: ['https://bad.test/subpath']
});

const csp = "default-src 'none'; script-src 'self' 'unsafe-inline'; connect-src 'self'";
function stripHtmlComments(h) { return h.replace(/<!--[\s\S]*?(?:-->|$)/g, ''); }

const ctrl = fallbackSandbox.injectCspIntoHtml('<!doctype html><html><head></head><body><script>fetch("https://evil.test")</script></body></html>', csp);
const expComment = fallbackSandbox.injectCspIntoHtml('<!doctype html><!-- <head> --><html><head></head><body><script>fetch("https://evil.test")</script></body></html>', csp);
const expOrder = fallbackSandbox.injectCspIntoHtml('<script src="https://evil.test/x.js"></script><head></head>', csp);
const expLinkOrder = fallbackSandbox.injectCspIntoHtml('<link rel="stylesheet" href="https://evil.test/x.css"><head></head>', csp);
const expCombined = fallbackSandbox.injectCspIntoHtml('<!doctype html><!-- <head> --><script>evil()</script><head></head>', csp);
const expNoHead = fallbackSandbox.injectCspIntoHtml('<script>evil()</script><div>hi</div>', csp);

// 2. Test DOMParser branch using a minimal DOM implementation.
function makeEl(tag) {
  const el = {
    tagName: tag.toUpperCase(),
    attrs: {},
    children: [],
    textContent: '',
    get firstChild() { return this.children[0] || null; },
    get firstElementChild() { return this.children.find(c => c.tagName) || null; },
    setAttribute(k, v) { this.attrs[k] = String(v); },
    insertBefore(node, ref) {
      const idx = ref ? this.children.indexOf(ref) : -1;
      if (idx === -1) this.children.push(node);
      else this.children.splice(idx, 0, node);
      node.parentNode = this;
      return node;
    },
    get outerHTML() {
      const attrStr = Object.entries(this.attrs)
        .map(([k, v]) => ' ' + k + '="' + v.replace(/&/g, '&amp;').replace(/"/g, '&quot;') + '"')
        .join('');
      const inner = this.textContent + this.children.map(c => c.outerHTML).join('');
      const lower = this.tagName.toLowerCase();
      if (lower === 'meta') return '<' + lower + attrStr + '>';
      return '<' + lower + attrStr + '>' + inner + '</' + lower + '>';
    }
  };
  return el;
}

class MockDOMParser {
  parseFromString(html) {
    const htmlEl = makeEl('html');
    const headEl = makeEl('head');
    const bodyEl = makeEl('body');
    if (html.includes('evil.test/x.js')) {
      const preScript = makeEl('script');
      preScript.setAttribute('src', 'https://evil.test/x.js');
      headEl.insertBefore(preScript, null);
    }
    htmlEl.insertBefore(headEl, null);
    htmlEl.insertBefore(bodyEl, null);
    return {
      documentElement: htmlEl,
      head: headEl,
      body: bodyEl,
      createElement: makeEl
    };
  }
}

const domSandbox = { URL, DOMParser: MockDOMParser };
vm.runInNewContext(snippet, domSandbox);
const domOut = domSandbox.injectCspIntoHtml('<!-- <head> --><script src="https://evil.test/x.js"></script><head></head>', csp);

console.log(JSON.stringify({
  injectedCsp,
  ctrlActiveCsp: stripHtmlComments(ctrl).includes('http-equiv="Content-Security-Policy"'),
  expCommentActiveCsp: stripHtmlComments(expComment).includes('http-equiv="Content-Security-Policy"'),
  expCommentScriptBeforeMeta: expComment.indexOf('__MCP_SANDBOX_TELEMETRY__') !== -1 && expComment.indexOf('__MCP_SANDBOX_TELEMETRY__') < expComment.indexOf('http-equiv="Content-Security-Policy"'),
  expOrderCspBeforeScript: expOrder.indexOf('http-equiv="Content-Security-Policy"') !== -1 && expOrder.indexOf('http-equiv="Content-Security-Policy"') < expOrder.indexOf('https://evil.test/x.js'),
  expLinkCspBeforeLink: expLinkOrder.indexOf('http-equiv="Content-Security-Policy"') !== -1 && expLinkOrder.indexOf('http-equiv="Content-Security-Policy"') < expLinkOrder.indexOf('https://evil.test/x.css'),
  expCombinedCspBeforeScript: stripHtmlComments(expCombined).includes('http-equiv="Content-Security-Policy"') && expCombined.indexOf('http-equiv="Content-Security-Policy"') < expCombined.indexOf('evil()'),
  expNoHeadCspBeforeScript: expNoHead.indexOf('http-equiv="Content-Security-Policy"') !== -1 && expNoHead.indexOf('http-equiv="Content-Security-Policy"') < expNoHead.indexOf('evil()'),
  domOutStartsDoctype: domOut.startsWith('<!DOCTYPE html>\n'),
  domOutTelemetryBeforeMeta: domOut.indexOf('__MCP_SANDBOX_TELEMETRY__') !== -1 && domOut.indexOf('__MCP_SANDBOX_TELEMETRY__') < domOut.indexOf('http-equiv="Content-Security-Policy"'),
  domOutMetaBeforeEvilScript: domOut.indexOf('http-equiv="Content-Security-Policy"') < domOut.indexOf('https://evil.test/x.js'),
  domOutPreservesSelf: domOut.includes("content=\"default-src 'none'; script-src 'self' 'unsafe-inline'; connect-src 'self'\"")
}));
`

	out, err := exec.Command(nodePath, "-e", nodeVerifier).CombinedOutput()
	if err != nil {
		t.Fatalf("node execution failed: %v\n%s", err, out)
	}

	var res struct {
		InjectedCsp                string `json:"injectedCsp"`
		CtrlActiveCsp              bool   `json:"ctrlActiveCsp"`
		ExpCommentActiveCsp        bool   `json:"expCommentActiveCsp"`
		ExpCommentScriptBeforeMeta bool   `json:"expCommentScriptBeforeMeta"`
		ExpOrderCspBeforeScript    bool   `json:"expOrderCspBeforeScript"`
		ExpLinkCspBeforeLink       bool   `json:"expLinkCspBeforeLink"`
		ExpCombinedCspBeforeScript bool   `json:"expCombinedCspBeforeScript"`
		ExpNoHeadCspBeforeScript   bool   `json:"expNoHeadCspBeforeScript"`
		DomOutStartsDoctype        bool   `json:"domOutStartsDoctype"`
		DomOutTelemetryBeforeMeta  bool   `json:"domOutTelemetryBeforeMeta"`
		DomOutMetaBeforeEvilScript bool   `json:"domOutMetaBeforeEvilScript"`
		DomOutPreservesSelf        bool   `json:"domOutPreservesSelf"`
	}
	if err := json.Unmarshal(out, &res); err != nil {
		t.Fatalf("failed to parse node output: %v\n%s", err, out)
	}

	if !strings.Contains(res.InjectedCsp, "connect-src 'self' https://api.example.com https://api.example.com:8443;") {
		t.Errorf("unexpected connect-src in sanitized CSP: %s", res.InjectedCsp)
	}
	if !strings.Contains(res.InjectedCsp, "https://cdn.example.com https://*.example.com") {
		t.Errorf("expected valid resourceDomains in CSP: %s", res.InjectedCsp)
	}
	if strings.Contains(res.InjectedCsp, "evil.test") || strings.Contains(res.InjectedCsp, "user:pass") || strings.Contains(res.InjectedCsp, "javascript:") || strings.Contains(res.InjectedCsp, "ftp://") || strings.Contains(res.InjectedCsp, "%3b") || strings.Contains(res.InjectedCsp, "bad.test") || strings.Contains(res.InjectedCsp, "https://* ") || strings.Contains(res.InjectedCsp, "https://*;") || strings.Contains(res.InjectedCsp, "http://*") || strings.Contains(res.InjectedCsp, "https://*.com") || strings.Contains(res.InjectedCsp, "*.*.") || strings.Contains(res.InjectedCsp, "foo*") || strings.Contains(res.InjectedCsp, "example.com.") {
		t.Errorf("sanitized CSP leaked disallowed domain/payload: %s", res.InjectedCsp)
	}
	if !strings.Contains(res.InjectedCsp, "frame-src 'none';") || !strings.Contains(res.InjectedCsp, "base-uri 'self';") {
		t.Errorf("expected invalid frameDomains/baseUriDomains to fall back to defaults: %s", res.InjectedCsp)
	}

	if !res.CtrlActiveCsp || !res.ExpCommentActiveCsp || !res.ExpCommentScriptBeforeMeta ||
		!res.ExpOrderCspBeforeScript || !res.ExpLinkCspBeforeLink || !res.ExpCombinedCspBeforeScript ||
		!res.ExpNoHeadCspBeforeScript || !res.DomOutStartsDoctype || !res.DomOutTelemetryBeforeMeta ||
		!res.DomOutMetaBeforeEvilScript || !res.DomOutPreservesSelf {
		t.Fatalf("injectCspIntoHtml security invariants failed: %+v", res)
	}
}
