// Package uiopt holds the option machinery shared by the bundled UI
// sub-packages (ui/scalar, ui/swaggerui, ui/redoc, ui/stoplight and
// their embedded twins). It is internal: only stdocs's own UI packages
// import it. Each UI package re-exports Option as its own UIOption type
// and Configuration as its own WithConfiguration, so the wiring lives in
// one place while the public API stays per-package.
package uiopt

import (
	"strconv"
	"strings"
)

// Settings accumulates the options passed to a UI sub-package's WithUI.
type Settings struct {
	// Config is the UI-native configuration set by WithConfiguration,
	// forwarded to stdocs.Config.UIConfig. nil when unset.
	Config map[string]any
	// CSSVariables are validated CSS custom properties set by
	// WithCSSVariables, applied to the docs page's root element. nil when
	// unset.
	CSSVariables map[string]string
}

// Option mutates Settings.
type Option func(*Settings)

// Apply folds opts into a fresh Settings.
func Apply(opts []Option) Settings {
	var s Settings
	for _, o := range opts {
		o(&s)
	}
	return s
}

// Configuration is the shared implementation of every UI's
// WithConfiguration: it records the configuration map for the UI to
// render into its docs page.
func Configuration(cfg map[string]any) Option {
	return func(s *Settings) { s.Config = cfg }
}

// Merge overlays over onto a copy of base, with over winning on key
// conflicts (a shallow, top-level merge). UI sub-packages use it to apply
// their CSP-safe defaults while letting a caller's WithConfiguration
// override any key. It returns nil when the result is empty, so a UI with
// no defaults and no caller config renders no configuration carrier and
// stays byte-identical to the unconfigured page.
func Merge(base, over map[string]any) map[string]any {
	if len(base) == 0 && len(over) == 0 {
		return nil
	}
	out := make(map[string]any, len(base)+len(over))
	for k, v := range base {
		out[k] = v
	}
	for k, v := range over {
		out[k] = v
	}
	return out
}

// CSSVariables is the shared implementation of a UI's WithCSSVariables:
// it records vars for the UI to apply as CSS custom properties. A name
// must be a custom property name ("--" followed by letters, digits,
// hyphens or underscores) and a value must be non-empty text without
// control characters, ';', '{', '}', '<', '>' or '\\'; anything else is a
// programming error and panics, like the other invalid-argument options.
// The map is copied, so later changes by the caller have no effect.
func CSSVariables(vars map[string]string) Option {
	cp := make(map[string]string, len(vars))
	for name, value := range vars {
		if !validVarName(name) {
			panic("stdocs: WithCSSVariables: " + strconv.Quote(name) + " is not a CSS custom property name (want \"--\" followed by letters, digits, '-' or '_')")
		}
		if !validVarValue(value) {
			panic("stdocs: WithCSSVariables: value of " + name + " (" + strconv.Quote(value) + ") must be non-empty text without control characters or any of ; { } < > \\")
		}
		cp[name] = value
	}
	return func(s *Settings) { s.CSSVariables = cp }
}

func validVarName(n string) bool {
	rest, ok := strings.CutPrefix(n, "--")
	if !ok || rest == "" {
		return false
	}
	for _, r := range rest {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_':
		default:
			return false
		}
	}
	return true
}

func validVarValue(v string) bool {
	if strings.TrimSpace(v) == "" {
		return false
	}
	for _, r := range v {
		if r < 0x20 || r == 0x7f || strings.ContainsRune(";{}<>\\", r) {
			return false
		}
	}
	return true
}

// CSSVariablesKey is the reserved configuration key under which a UI's
// CSS custom properties travel to its docs page in the JSON configuration
// carrier. The page's initializer removes it before the rest reaches the
// UI, so it is never an option of the UI itself.
const CSSVariablesKey = "cssVariables"

// ConfigWithVariables returns the configuration to forward to the page:
// base overlaid by s.Config, plus s.CSSVariables under CSSVariablesKey
// when set (which wins over a same-named key in s.Config).
func (s Settings) ConfigWithVariables(base map[string]any) map[string]any {
	cfg := Merge(base, s.Config)
	if len(s.CSSVariables) == 0 {
		// Never forward an unvalidated CSSVariablesKey (a map built by
		// hand and handed to Configuration): the initializer applies
		// whatever it finds there.
		delete(cfg, CSSVariablesKey)
		if len(cfg) == 0 {
			return nil
		}
		return cfg
	}
	if cfg == nil {
		cfg = map[string]any{}
	}
	cfg[CSSVariablesKey] = s.CSSVariables
	return cfg
}

// RedocConfiguration is Configuration for the Redoc UIs: Redoc 3 no
// longer reads the Redoc 2 "theme" option, so a map carrying one is a
// migration mistake that would otherwise be silently ignored; the
// CSSVariablesKey carrier is reserved for the validated WithCSSVariables.
func RedocConfiguration(cfg map[string]any) Option {
	if _, ok := cfg[CSSVariablesKey]; ok {
		panic("stdocs: \"" + CSSVariablesKey + "\" is reserved for WithCSSVariables, which validates it; pass the CSS custom properties to WithCSSVariables instead")
	}
	if _, ok := cfg["theme"]; ok {
		panic("stdocs: Redoc 3 no longer reads the \"theme\" option; theme with WithCSSVariables (CSS custom properties) instead")
	}
	return Configuration(cfg)
}
