package redoc_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/FumingPower3925/stdocs"
	"github.com/FumingPower3925/stdocs/ui/redoc"
)

func TestRedoc_Option(t *testing.T) {
	cfg := &stdocs.Config{}
	redoc.WithUI()(cfg)
	if !strings.Contains(cfg.UIDoc, "redoc") {
		t.Errorf("expected redoc reference, got %s", cfg.UIDoc)
	}
}

func TestRedoc_EndToEnd(t *testing.T) {
	mux := stdocs.New(stdocs.WithTitle("Redoc Demo"), redoc.WithUI())
	mux.HandleFunc("GET /x", func(w http.ResponseWriter, r *http.Request) {})
	rr := httptest.NewRecorder()
	req := httptest.NewRequest("GET", "/docs/", nil)
	mux.Docs().ServeHTTP(rr, req)
	body := rr.Body.String()
	if !strings.Contains(body, "cdn.jsdelivr.net") {
		t.Errorf("body should reference CDN: %s", body)
	}
	if !strings.Contains(body, "Redoc Demo") {
		t.Errorf("body should contain title: %s", body)
	}
}

func TestRedoc_DefaultsDisableTelemetry(t *testing.T) {
	cfg := &stdocs.Config{}
	redoc.WithUI()(cfg)
	if cfg.UIConfig["disableTelemetry"] != true {
		t.Errorf("UIConfig = %v, want disableTelemetry=true (Redoc 3 reports to otel.cloud.redocly.com otherwise)", cfg.UIConfig)
	}
	redoc.WithUI(redoc.WithConfiguration(map[string]any{"disableTelemetry": false}))(cfg)
	if cfg.UIConfig["disableTelemetry"] != false {
		t.Errorf("caller config must override the default, got %v", cfg.UIConfig)
	}
}

func TestRedoc_ESModulePage(t *testing.T) {
	mux := stdocs.New(redoc.WithUI(redoc.WithCSSVariables(map[string]string{"--bg-color": "#fafafa"})))
	rr := httptest.NewRecorder()
	mux.Docs().ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/docs/", nil))
	body := rr.Body.String()
	for _, want := range []string{
		`<script type="importmap">{"imports":{"redoc":"https://cdn.jsdelivr.net/npm/redoc@3.5.0/bundles/redoc.standalone.module.js"},"integrity":{"https://cdn.jsdelivr.net/npm/redoc@3.5.0/bundles/redoc.standalone.module.js":"sha384-`,
		`<link rel="modulepreload" href="https://cdn.jsdelivr.net/npm/redoc@3.5.0/bundles/redoc.standalone.module.js" integrity="sha384-`,
		`crossorigin="anonymous">`,
		`<script type="module">`,
		`"cssVariables":{"--bg-color":"#fafafa"}`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("page lacks %q:\n%s", want, body)
		}
	}
	if strings.Contains(body, "Redoc.init") {
		t.Error("page still uses the Redoc 2 global Redoc.init")
	}
}

func TestRedoc_RejectsLegacyThemeAndBadVariables(t *testing.T) {
	for name, f := range map[string]func(){
		"theme":    func() { redoc.WithConfiguration(map[string]any{"theme": map[string]any{}}) },
		"carrier":  func() { redoc.WithConfiguration(map[string]any{"cssVariables": map[string]any{"--a": "x"}}) },
		"var name": func() { redoc.WithCSSVariables(map[string]string{"color": "red"}) },
		"var val":  func() { redoc.WithCSSVariables(map[string]string{"--a": "red;}"}) },
	} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("%s: no panic", name)
				}
			}()
			f()
		}()
	}
}
