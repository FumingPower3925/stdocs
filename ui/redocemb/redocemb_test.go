package redocemb_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/FumingPower3925/stdocs"
	"github.com/FumingPower3925/stdocs/ui/redocemb"
)

func TestWithUI_ReplacesUIDoc(t *testing.T) {
	cfg := &stdocs.Config{}
	redocemb.WithUI()(cfg)
	if !strings.Contains(cfg.UIDoc, "redoc.standalone.js") {
		t.Errorf("WithUI should set UIDoc to the redoc HTML, got: %.50s", cfg.UIDoc)
	}
}

func TestWithUI_EndToEnd(t *testing.T) {
	mux := stdocs.New(stdocs.WithTitle("Redoc Demo"), redocemb.WithUI())
	mux.HandleFunc("GET /x", func(w http.ResponseWriter, r *http.Request) {})
	rr := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/docs/", nil)
	mux.Docs().ServeHTTP(rr, req)
	body := rr.Body.String()
	// The asset URL must be relative so the page works under
	// WithDocsPrefix and reverse proxies.
	if !strings.Contains(body, `<script type="module">`) || !strings.Contains(body, `from "./_assets/redoc.standalone.js"`) {
		t.Errorf("body should reference the embedded asset relatively: %s", body)
	}
	if strings.Contains(body, "/docs/_assets/") {
		t.Errorf("body must not hardcode the /docs prefix: %s", body)
	}
	if !strings.Contains(body, "Redoc Demo") {
		t.Errorf("body should contain title: %s", body)
	}
}

func TestAssetHandler_ServesBundle(t *testing.T) {
	handler := redocemb.AssetHandler()
	rr := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/redoc.standalone.js", nil)
	handler.ServeHTTP(rr, req)
	if rr.Code != 200 {
		t.Fatalf("GET /redoc.standalone.js = %d, want 200 (the bundle ships vendored in assets/)", rr.Code)
	}
	if got := rr.Header().Get("Cache-Control"); got != "public, max-age=31536000, immutable" {
		t.Errorf("Cache-Control = %q, want immutable caching", got)
	}
	// Redoc 3 is an ES module: browsers refuse to run a module script
	// that is not served as JavaScript, so the type must not depend on
	// the host's MIME table.
	if got := rr.Header().Get("Content-Type"); got != "text/javascript; charset=utf-8" {
		t.Errorf("Content-Type = %q, want text/javascript; charset=utf-8", got)
	}
	if got := rr.Header().Get("X-Content-Type-Options"); got != "nosniff" {
		t.Errorf("X-Content-Type-Options = %q, want nosniff", got)
	}
}

func TestWithUI_DefaultsDisableTelemetry(t *testing.T) {
	cfg := &stdocs.Config{}
	redocemb.WithUI()(cfg)
	if cfg.UIConfig["disableTelemetry"] != true {
		t.Errorf("UIConfig = %v, want disableTelemetry=true (Redoc 3 reports to otel.cloud.redocly.com otherwise)", cfg.UIConfig)
	}
	redocemb.WithUI(redocemb.WithConfiguration(map[string]any{"disableTelemetry": false}))(cfg)
	if cfg.UIConfig["disableTelemetry"] != false {
		t.Errorf("caller config must override the default, got %v", cfg.UIConfig)
	}
}

func TestWithCSSVariables(t *testing.T) {
	cfg := &stdocs.Config{}
	redocemb.WithUI(
		redocemb.WithConfiguration(map[string]any{"hideDownloadButton": true}),
		redocemb.WithCSSVariables(map[string]string{"--bg-color": "#fafafa"}),
	)(cfg)
	if cfg.UIConfig["hideDownloadButton"] != true || cfg.UIConfig["disableTelemetry"] != true {
		t.Errorf("UIConfig lost options: %v", cfg.UIConfig)
	}
	vars, _ := cfg.UIConfig["cssVariables"].(map[string]string)
	if vars["--bg-color"] != "#fafafa" {
		t.Errorf("cssVariables = %v", cfg.UIConfig["cssVariables"])
	}

	mux := stdocs.New(redocemb.WithUI(redocemb.WithCSSVariables(map[string]string{"--bg-color": "#fafafa"})))
	rr := httptest.NewRecorder()
	mux.Docs().ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/docs/", nil))
	if !strings.Contains(rr.Body.String(), `"cssVariables":{"--bg-color":"#fafafa"}`) {
		t.Errorf("page lacks the cssVariables carrier: %s", rr.Body)
	}
}

func TestWithCSSVariables_Invalid(t *testing.T) {
	for name, vars := range map[string]map[string]string{
		"no dashes":     {"bg-color": "red"},
		"bare dashes":   {"--": "red"},
		"space in name": {"--a b": "red"},
		"empty value":   {"--a": " "},
		"semicolon":     {"--a": "red; x: y"},
		"brace":         {"--a": "red}"},
		"angle":         {"--a": "</style>"},
		"newline":       {"--a": "red\nblue"},
		"backslash":     {"--a": "\\"},
	} {
		t.Run(name, func(t *testing.T) {
			defer func() {
				if recover() == nil {
					t.Errorf("WithCSSVariables(%v) did not panic", vars)
				}
			}()
			redocemb.WithCSSVariables(vars)
		})
	}
	redocemb.WithCSSVariables(map[string]string{"--font-family-base": `"Inter", sans-serif`, "--x_1": "rgb(0 0 0 / 50%)"})
}

func TestWithConfiguration_RejectsCSSVariablesCarrier(t *testing.T) {
	defer func() {
		if r, _ := recover().(string); !strings.Contains(r, "WithCSSVariables") {
			t.Errorf("recover() = %q, want a panic pointing at WithCSSVariables", r)
		}
	}()
	redocemb.WithConfiguration(map[string]any{"cssVariables": map[string]any{"--a": "x"}})
}

func TestWithConfiguration_RejectsLegacyTheme(t *testing.T) {
	defer func() {
		r := recover()
		if s, _ := r.(string); !strings.Contains(s, "WithCSSVariables") {
			t.Errorf("recover() = %v, want a panic pointing at WithCSSVariables", r)
		}
	}()
	redocemb.WithConfiguration(map[string]any{"theme": map[string]any{"colors": map[string]any{}}})
}

func TestAssetHandler_DirectoryIs404(t *testing.T) {
	handler := redocemb.AssetHandler()
	for _, p := range []string{"/", "/subdir/"} {
		rr := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, p, nil)
		handler.ServeHTTP(rr, req)
		if rr.Code != http.StatusNotFound {
			t.Errorf("GET %s = %d, want 404 (no directory listings)", p, rr.Code)
		}
	}
}

func TestAssetHandler_MissingFileIs404(t *testing.T) {
	handler := redocemb.AssetHandler()
	rr := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/nope.js", nil)
	handler.ServeHTTP(rr, req)
	if rr.Code != http.StatusNotFound {
		t.Errorf("GET /nope.js = %d, want 404", rr.Code)
	}
}

// TestEmbeddedUnderMountedPrefix proves the module import and the asset
// route agree under a non-root route prefix: the page imports
// ./_assets/..., which resolves beside the docs page, and the route the
// mux registered serves it as JavaScript.
func TestEmbeddedUnderMountedPrefix(t *testing.T) {
	mux := stdocs.New(stdocs.WithDocsPrefix("/internal/apidocs"), redocemb.WithUI())
	mux.HandleFunc("GET /x", func(w http.ResponseWriter, r *http.Request) {})
	mux.Mount()

	page := httptest.NewRecorder()
	mux.ServeHTTP(page, httptest.NewRequest(http.MethodGet, "/internal/apidocs/", nil))
	if page.Code != 200 || !strings.Contains(page.Body.String(), `from "./_assets/redoc.standalone.js"`) {
		t.Fatalf("page = %d %s", page.Code, page.Body)
	}
	if strings.Contains(page.Body.String(), "/internal/apidocs") {
		t.Errorf("page must not hardcode the prefix: %s", page.Body)
	}
	asset := httptest.NewRecorder()
	mux.ServeHTTP(asset, httptest.NewRequest(http.MethodGet, "/internal/apidocs/_assets/redoc.standalone.js", nil))
	if asset.Code != 200 || asset.Header().Get("Content-Type") != "text/javascript; charset=utf-8" {
		t.Errorf("asset = %d %q", asset.Code, asset.Header().Get("Content-Type"))
	}
}
