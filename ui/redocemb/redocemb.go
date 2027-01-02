// Package redocemb provides an embedded (air-gapped) Redoc UI for
// stdocs.
//
// Unlike the sibling ui/redoc package, which loads Redoc from a
// CDN at page-load time, ui/redocemb vendors the Redoc JavaScript
// bundle in your binary so the docs UI works without an internet
// connection.
//
// The vendored bundle is pinned to redoc@3.5.0 and its sha384 SRI
// hash is set in the sibling ui/redoc package. Redoc 3 is a single ES
// module that carries its own styles, so the embedded asset set is that
// one file, served as text/javascript whatever the host's MIME table
// says.
//
// Redoc 3 is themed with CSS custom properties rather than the Redoc 2
// "theme" option; see WithCSSVariables. Redoc's anonymous telemetry is
// disabled by default.
//
// To use it:
//
//	import (
//	    "net/http"
//	    "github.com/FumingPower3925/stdocs"
//	    "github.com/FumingPower3925/stdocs/ui/redocemb"
//	)
//
//	mux := stdocs.New(stdocs.WithTitle("My API"), redocemb.WithUI())
//	mux.HandleFunc("GET /x", h)
//	mux.Mount() // registers the docs AND the embedded asset route
//
// Mount registers the asset route automatically (and tolerates a
// pre-existing manual registration). Only a manually mounted docs
// handler needs its own asset registration:
//
//	mux.ServeMux.Handle("GET /docs/", mux.Docs())
//	mux.ServeMux.Handle("GET /docs/_assets/", http.StripPrefix(
//	    "/docs/_assets/", redocemb.AssetHandler()))
//
// The asset handler adds about 2.5 MB to your binary and is only
// included if you import this sub-package.
package redocemb

import (
	"embed"
	"io/fs"
	"net/http"
	"path"
	"strings"

	"github.com/FumingPower3925/stdocs"
	"github.com/FumingPower3925/stdocs/internal/uiopt"
)

// Maintainer-only: re-vendors the pinned Redoc bundle into assets/.
// Consumers never need to run this; the bundle ships in-repo (and
// `go generate` cannot run inside the module cache anyway). Bumping
// the version requires updating redocVersion, the URL below, the
// SRI hash in ui/redoc, and the hash pin in the tests.
//go:generate bash -c "curl -fsSL https://cdn.jsdelivr.net/npm/redoc@3.5.0/bundles/redoc.standalone.module.js -o assets/redoc.standalone.js"

// redocVersion is the version of redoc vendored under assets/. It
// must match the devDependencies entry in the repo-root
// package.json.
const redocVersion = "3.5.0"

//go:embed assets/*
var assetsFS embed.FS

// assetsSubFS is the assets/ subdirectory as a rooted fs.FS.
var assetsSubFS, _ = fs.Sub(assetsFS, "assets")

// UIOption configures the embedded Redoc UI installed by WithUI.
type UIOption = uiopt.Option

// WithConfiguration passes Redoc options to the docs page. The map is
// passed as the options object to Redoc's init, so its keys are Redoc's
// options — for example "disableSearch", "hideDownloadButton" or
// "expandResponses". The spec URL is the first argument to init and is
// set by stdocs. Keys override the defaults (see defaultConfig) at the
// TOP LEVEL only. See the Redoc options reference:
// https://redocly.com/docs/redoc/config
//
// Redoc 3 no longer reads the Redoc 2 "theme" option, so
// WithConfiguration panics if the map carries a "theme" key. Theme with
// WithCSSVariables instead.
func WithConfiguration(cfg map[string]any) UIOption {
	return uiopt.RedocConfiguration(cfg)
}

// WithCSSVariables themes Redoc 3 with CSS custom properties, applied to
// the page's root element, for example:
//
//	redocemb.WithCSSVariables(map[string]string{
//	    "--text-color-primary": "#1a1a2e",
//	    "--bg-color":           "#fafafa",
//	})
//
// Names must be custom properties ("--" followed by letters, digits, '-'
// or '_'); values must be non-empty and free of control characters and
// of the characters ; { } < > and backslash. Anything else panics, like
// the other options that take invalid-argument input. The variables are
// set through the CSSOM by the page's initializer, so they need no CSP
// relaxation. See the Redoc CSS-variables reference for the names:
// https://redocly.com/docs/platform/branding/css-variables
func WithCSSVariables(vars map[string]string) UIOption {
	return uiopt.CSSVariables(vars)
}

// defaultConfig turns off Redoc 3's anonymous usage telemetry, which
// would report to otel.cloud.redocly.com; the embedded page makes no
// off-origin connection. A caller's WithConfiguration overrides it.
func defaultConfig() map[string]any {
	return map[string]any{"disableTelemetry": true}
}

// WithUI returns a stdocs.Option that replaces the default docs
// page with the embedded Redoc. Pass WithConfiguration to forward
// Redoc-native options and WithCSSVariables to theme it.
func WithUI(opts ...UIOption) stdocs.Option {
	s := uiopt.Apply(opts)
	return func(c *stdocs.Config) {
		c.UIDoc = html
		c.Assets = AssetHandler()
		c.UICSP = cspPolicy
		c.UIConfig = s.ConfigWithVariables(defaultConfig())
	}
}

// cspPolicy is the Content-Security-Policy served with the embedded
// Redoc docs page. Every asset is same-origin ('self'). style-src keeps
// 'unsafe-inline' because Redoc 3 (styled-components) injects <style>
// elements at runtime, while script-src has no 'unsafe-inline'. Redoc is
// started by an inline module initializer pinned by sha256 hash
// (recomputed from the served page by the parity test, so it cannot
// drift). Redoc 3 needs no worker, eval or font, so none is allowed. Its
// anonymous telemetry (otel.cloud.redocly.com) is switched off by
// defaultConfig and would be blocked by connect-src 'self' anyway; the
// "API docs by" logo on cdn.redoc.ly is deliberately not allowed
// (img-src), so the page makes no network call off the origin — Redoc
// hides the logo when it fails to load. Browser-verified by the uismoke
// CSP test; override with stdocs.WithCSP.
const cspPolicy = "default-src 'none'; base-uri 'none'; form-action 'none'; " +
	"frame-ancestors 'self'; img-src 'self' data:; font-src 'self' data:; " +
	"connect-src 'self'; " +
	"style-src 'self' 'unsafe-inline'; " +
	"script-src 'self' 'sha256-JZ/gzQTfVWd6SaQ9hIqbSaXqZ2ByJmWRkzIUOXCM/UA='"

// contentTypes are the explicit, OS-independent types of the embedded
// assets. Redoc 3's bundle is an ES module, which browsers only execute
// when served with a JavaScript MIME type.
var contentTypes = map[string]string{
	".js":  "text/javascript; charset=utf-8",
	".mjs": "text/javascript; charset=utf-8",
	".css": "text/css; charset=utf-8",
}

// AssetHandler returns an http.Handler that serves the embedded
// Redoc ES module bundle at the root, with explicit
// JavaScript/CSS content types. File responses carry an
// immutable Cache-Control header; directory requests return 404.
// Mount it on your mux with a path strip, e.g.:
//
//	mux.Handle("GET /docs/_assets/", http.StripPrefix("/docs/_assets/", redocemb.AssetHandler()))
func AssetHandler() http.Handler {
	fileServer := http.FileServer(http.FS(assetsSubFS))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
		if name == "" || name == "." || strings.HasSuffix(r.URL.Path, "/") {
			http.NotFound(w, r)
			return
		}
		info, err := fs.Stat(assetsSubFS, name)
		if err != nil || info.IsDir() {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		// Module scripts are refused unless served as JavaScript, and
		// the host's MIME table (mime.TypeByExtension reads the OS
		// files) is not under our control, so fix the types.
		if ct, ok := contentTypes[strings.ToLower(path.Ext(name))]; ok {
			w.Header().Set("Content-Type", ct)
		}
		fileServer.ServeHTTP(w, r)
	})
}

// html uses relative asset URLs so the page works under any docs
// prefix (stdocs.WithDocsPrefix) or reverse proxy: the docs page is
// always served at <prefix>/, so "_assets/..." resolves to
// <prefix>/_assets/... in the browser.
const html = `<!doctype html>
<html>
<head>
<meta charset="utf-8">
<title>{{.Title}}</title>
<meta name="viewport" content="width=device-width, initial-scale=1">
<style>body{margin:0;padding:0}</style>
</head>
<body>
<div id="redoc"></div>
{{if .ConfigJSON}}<script id="redoc-config" type="application/json">{{.ConfigJSON}}</script>
{{end}}<script type="module">
import { init } from "./_assets/redoc.standalone.js";
const el = document.getElementById('redoc-config');
const cfg = el ? JSON.parse(el.textContent) : {};
const vars = cfg.cssVariables || {};
delete cfg.cssVariables;
for (const [name, val] of Object.entries(vars)) document.documentElement.style.setProperty(name, val);
init('{{.SpecURL}}', cfg, document.getElementById('redoc'));
</script>
</body>
</html>`
