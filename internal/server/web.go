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
	"bytes"
	"embed"
	"fmt"
	"io"
	"io/fs"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
)

//go:embed all:static
var staticContent embed.FS

const (
	// uiContentSecurityPolicy applies to /ui pages that do not host MCP App iframe.srcdoc documents.
	uiContentSecurityPolicy = "default-src 'self'; script-src 'self' https://accounts.google.com/gsi/client; style-src 'self' 'unsafe-inline' https://fonts.googleapis.com https://accounts.google.com/gsi/style; font-src 'self' https://fonts.gstatic.com; img-src 'self' data: https:; connect-src 'self' https://accounts.google.com https://oauth2.googleapis.com; frame-src 'self' https://accounts.google.com; object-src 'none'; base-uri 'self'; frame-ancestors 'none'"

	// uiAppHostContentSecurityPolicy applies to /ui/tools and /ui/toolsets, which render
	// MCP Apps inside sandboxed iframe.srcdoc frames. Browsers inherit parent fetch directives
	// (such as script-src and connect-src) into about:srcdoc and intersect them with the
	// iframe's own <meta> CSP, which would block MCP App inline/resource scripts and allowed
	// connectDomains. Restrict plugins and clickjacking at the host layer while delegating
	// per-app fetch controls to the sanitized <meta> CSP injected by toolDisplay.js.
	uiAppHostContentSecurityPolicy = "object-src 'none'; frame-ancestors 'none'"
)

func setUISecurityHeaders(w http.ResponseWriter, csp string) {
	w.Header().Set("Content-Security-Policy", csp)
	w.Header().Set("X-Frame-Options", "DENY")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "no-referrer")
}

// webRouter creates a router that represents the routes under /ui
func webRouter() (chi.Router, error) {
	r := chi.NewRouter()
	r.Use(middleware.StripSlashes)
	r.Use(func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			setUISecurityHeaders(w, uiContentSecurityPolicy)
			next.ServeHTTP(w, r)
		})
	})

	// direct routes for html pages to provide clean URLs
	r.Get("/", func(w http.ResponseWriter, r *http.Request) {
		serveHTML(w, r, "static/index.html", uiContentSecurityPolicy)
	})
	r.Get("/tools", func(w http.ResponseWriter, r *http.Request) {
		serveHTML(w, r, "static/tools.html", uiAppHostContentSecurityPolicy)
	})
	r.Get("/toolsets", func(w http.ResponseWriter, r *http.Request) {
		serveHTML(w, r, "static/toolsets.html", uiAppHostContentSecurityPolicy)
	})

	// handler for all other static files/assets
	staticFS, _ := fs.Sub(staticContent, "static")
	r.Handle("/*", http.StripPrefix("/ui", http.FileServer(http.FS(staticFS))))

	return r, nil
}

func serveHTML(w http.ResponseWriter, r *http.Request, filepath string, csp string) {
	setUISecurityHeaders(w, csp)
	w.Header().Set("Cache-Control", "no-cache, no-store, must-revalidate, max-age=0")
	w.Header().Set("Pragma", "no-cache")
	w.Header().Set("Expires", "0")

	file, err := staticContent.Open(filepath)
	if err != nil {
		http.Error(w, "File not found", http.StatusNotFound)
		return
	}
	defer file.Close()

	fileBytes, err := io.ReadAll(file)
	if err != nil {
		http.Error(w, fmt.Sprintf("Error reading file: %v", err), http.StatusInternalServerError)
		return
	}

	fileInfo, err := file.Stat()
	if err != nil {
		return
	}
	http.ServeContent(w, r, fileInfo.Name(), fileInfo.ModTime(), bytes.NewReader(fileBytes))
}
