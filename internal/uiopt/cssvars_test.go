package uiopt

import (
	"strings"
	"testing"
)

func TestCSSVariablesAndConfigWithVariables(t *testing.T) {
	s := Apply([]Option{
		Configuration(map[string]any{"a": 1, CSSVariablesKey: "ignored"}),
		CSSVariables(map[string]string{"--x": "1px"}),
	})
	cfg := s.ConfigWithVariables(map[string]any{"d": true})
	vars, _ := cfg[CSSVariablesKey].(map[string]string)
	if cfg["a"] != 1 || cfg["d"] != true || vars["--x"] != "1px" {
		t.Errorf("cfg = %v", cfg)
	}
	if got := Apply(nil).ConfigWithVariables(nil); got != nil {
		t.Errorf("empty settings produced %v, want nil", got)
	}
	if got := Apply([]Option{CSSVariables(map[string]string{"--y": "2"})}).ConfigWithVariables(nil); got[CSSVariablesKey] == nil {
		t.Errorf("variables alone must still produce a config, got %v", got)
	}
}

func TestCSSVariablesCopiesInput(t *testing.T) {
	in := map[string]string{"--x": "1"}
	opt := CSSVariables(in)
	in["--x"] = "2"
	if got := Apply([]Option{opt}).CSSVariables["--x"]; got != "1" {
		t.Errorf("variable changed after the call: %q", got)
	}
}

func TestRedocConfigurationRejectsTheme(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Error("theme key accepted")
		}
	}()
	RedocConfiguration(map[string]any{"theme": 1})
}

func TestReservedCarrierKeyCannotBypassValidation(t *testing.T) {
	// Configuration (the plain pass-through) used with a hand-built
	// carrier and no WithCSSVariables: the key must not reach the page.
	s := Apply([]Option{Configuration(map[string]any{CSSVariablesKey: map[string]string{"--x": "red; } </style>"}, "a": 1})})
	cfg := s.ConfigWithVariables(map[string]any{"d": true})
	if _, ok := cfg[CSSVariablesKey]; ok || cfg["a"] != 1 || cfg["d"] != true {
		t.Errorf("cfg = %v, want the carrier stripped and the rest kept", cfg)
	}
	only := Apply([]Option{Configuration(map[string]any{CSSVariablesKey: "x"})})
	if got := only.ConfigWithVariables(nil); got != nil {
		t.Errorf("config of only the carrier = %v, want nil", got)
	}
	if _, ok := s.Config[CSSVariablesKey]; !ok {
		t.Error("ConfigWithVariables must not mutate the caller's map")
	}

	// RedocConfiguration refuses it outright, pointing at the validated option.
	defer func() {
		if r, _ := recover().(string); !strings.Contains(r, "WithCSSVariables") {
			t.Errorf("recover() = %q, want a panic pointing at WithCSSVariables", r)
		}
	}()
	RedocConfiguration(map[string]any{CSSVariablesKey: map[string]string{"--x": "1"}})
}
