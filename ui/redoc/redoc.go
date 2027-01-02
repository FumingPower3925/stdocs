// Package redoc provides a Redoc UI for stdocs.
//
// Redoc is a clean, three-pane OpenAPI viewer, loaded from a CDN. To use
// it, import this sub-package and pass redoc.WithUI() to stdocs.New or
// stdocs.DocsHandler:
//
//	import (
//	    "github.com/FumingPower3925/stdocs"
//	    "github.com/FumingPower3925/stdocs/ui/redoc"
//	)
//
//	mux := stdocs.New(stdocs.WithTitle("My API"), redoc.WithUI())
//	mux.HandleFunc("GET /x", h)
//	mux.Mount()
//
// This sub-package adds the Redoc HTML to the docs handler. Redoc 3 is a
// single ES module (redoc.standalone.module.js) that carries its own styles and
// is loaded from cdn.jsdelivr.net at page load time, so an internet
// connection is required.
//
// The CDN URL is pinned to a specific version (3.5.0). The module is
// declared in an inline import map whose "integrity" table carries the
// sha384 hash (the preload link repeats it with crossorigin="anonymous"),
// and the inline initializer imports the module through that map, so every
// fetch of it is verified and the browser only runs bytes that match the
// pin. The import map is pinned in the CSP by a hash computed at package
// initialisation. Bumping the pinned version
// requires re-computing the hash (the recipe is inlined above the hash
// constant below). For an air-gapped build, use the ui/redocemb
// sub-package instead — it vendors the bundle in-repo.
//
// Redoc 3 is themed with CSS custom properties rather than the Redoc 2
// "theme" option; see WithCSSVariables. Redoc's anonymous telemetry is
// disabled by default; see WithConfiguration.
package redoc

import (
	"crypto/sha256"
	"encoding/base64"
	"fmt"

	"github.com/FumingPower3925/stdocs"
	"github.com/FumingPower3925/stdocs/internal/uiopt"
)

// redocVersion is the version of redoc this package is pinned to.
// Bumping this requires updating the SRI hash below and
// re-vendoring the bundle in ui/redocemb.
const redocVersion = "3.5.0"

// redocSRIHash is the sha384 SRI hash of bundles/redoc.standalone.module.js at
// the pinned version. Re-compute with:
//
//	curl -fsSL "https://cdn.jsdelivr.net/npm/redoc@<ver>/bundles/redoc.standalone.module.js" \
//	    | openssl dgst -sha384 -binary | openssl base64 -A
const redocSRIHash = "sha384-Wx7CslRQb4ktwqZ+0JGnEaD46QjSD3UiXqQrBGb52BzHF83e8Vs1jodxyshDOMqK"

// UIOption configures the Redoc UI installed by WithUI.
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
//	redoc.WithCSSVariables(map[string]string{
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

// defaultConfig turns off what cannot work under the strict default
// Content-Security-Policy: Redoc 3 reports anonymous usage telemetry to
// otel.cloud.redocly.com (blocked by connect-src 'self'), so it is
// disabled and the page makes no third-party connection. A caller's
// WithConfiguration overrides it key-by-key.
func defaultConfig() map[string]any {
	return map[string]any{"disableTelemetry": true}
}

// WithUI returns a stdocs.Option that replaces the default docs
// page with Redoc. Pass WithConfiguration to forward Redoc-native
// options and WithCSSVariables to theme it.
func WithUI(opts ...UIOption) stdocs.Option {
	s := uiopt.Apply(opts)
	return func(c *stdocs.Config) {
		c.UIDoc = redocHTML
		c.UICSP = cspPolicy
		c.UIConfig = s.ConfigWithVariables(defaultConfig())
	}
}

// importMap is the import map that makes the SRI pin binding. The page
// maps the bare specifier "redoc" to the pinned URL and declares that
// URL's integrity in the map's "integrity" table, so every fetch of the
// module the browser makes — the preload and the import alike — is
// verified, not just the first. (A rel=modulepreload integrity attribute
// alone only covers the preload fetch: a CDN that answers the preload
// with the right bytes and a later request with other bytes, or one that
// marks the response no-store so the import re-fetches, would otherwise
// run unverified code.) The text is static, so cspPolicy can pin its
// sha256 at package initialisation.
var importMap = fmt.Sprintf(`{"imports":{"redoc":%[1]q},"integrity":{%[1]q:%[2]q}}`, redocURL, redocSRIHash)

// importMapHash is the CSP source expression of the inline import map.
// Browsers enforce script-src on <script type="importmap"> like any other
// inline script, so the hash is computed from the same text the page
// embeds instead of being pinned by hand: a version bump (which changes
// redocVersion and redocSRIHash, all cmd/sync-ui-bundles rewrites) cannot
// leave it stale.
var importMapHash = func() string {
	sum := sha256.Sum256([]byte(importMap))
	return "'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'"
}()

// initHash is the CSP source expression of the inline module initializer
// in redocHTML, as rendered (the parity test recomputes it from the served
// page). The initializer mentions neither the version nor the URL — it
// imports the "redoc" import-map specifier — so a bump does not change it.
const initHash = "'sha256-tm3ZwMwS8RQfbCf1PpdOCJvOp89q0kPnoQw3qvNA9D4='"

// cspPolicy is the Content-Security-Policy served with the Redoc docs
// page. The module loads from jsdelivr, so script-src names that host and
// pins the two inline scripts by sha256: the import map (computed in
// importMapHash) and the module initializer (initHash); there is no
// 'unsafe-inline' for scripts. style-src is 'unsafe-inline' only: Redoc 3
// (styled-components) injects <style> elements at runtime, and its CSS is
// bundled in the module, so no stylesheet comes from jsdelivr. Redoc 3
// needs no worker, eval or font, so none is allowed. Its anonymous
// telemetry (otel.cloud.redocly.com) is switched off by defaultConfig and
// would be blocked by connect-src 'self' anyway; the "API docs by" logo
// on cdn.redoc.ly is deliberately not allowed (img-src), so the page
// makes no third-party connection besides the jsdelivr module — Redoc
// hides the logo when it fails to load. Browser-verified by the uismoke
// CSP test; override with stdocs.WithCSP.
var cspPolicy = "default-src 'none'; base-uri 'none'; form-action 'none'; " +
	"frame-ancestors 'self'; img-src 'self' data:; font-src 'self' data:; " +
	"connect-src 'self'; " +
	"style-src 'unsafe-inline'; " +
	"script-src https://cdn.jsdelivr.net " + importMapHash + " " + initHash

var redocHTML = fmt.Sprintf(`<!doctype html>
<html>
<head>
<meta charset="utf-8">
<title>{{.Title}}</title>
<meta name="viewport" content="width=device-width, initial-scale=1">
<style>body{margin:0;padding:0}</style>
<script type="importmap">%[1]s</script>
<link rel="modulepreload" href="%[2]s" integrity="%[3]s" crossorigin="anonymous">
</head>
<body>
<div id="redoc"></div>
{{if .ConfigJSON}}<script id="redoc-config" type="application/json">{{.ConfigJSON}}</script>
{{end}}<script type="module">
import { init } from "redoc";
const el = document.getElementById('redoc-config');
const cfg = el ? JSON.parse(el.textContent) : {};
const vars = cfg.cssVariables || {};
delete cfg.cssVariables;
for (const [name, val] of Object.entries(vars)) document.documentElement.style.setProperty(name, val);
init('{{.SpecURL}}', cfg, document.getElementById('redoc'));
</script>
</body>
</html>`, importMap, redocURL, redocSRIHash)

// redocURL is the pinned CDN URL of the Redoc ES module.
const redocURL = "https://cdn.jsdelivr.net/npm/redoc@" + redocVersion + "/bundles/redoc.standalone.module.js"
