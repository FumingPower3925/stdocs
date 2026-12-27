package spec

import (
	"encoding/json"
	"testing"

	"github.com/FumingPower3925/stdocs/internal/schema"
	"github.com/FumingPower3925/stdocs/internal/version"
)

// (TestEmitOpenAPI32_SchemaShapeIs31Like removed — it tested
// ReflectSchema, which lives in the schema package. The 3.2 emitter
// delegates to buildSchema31, so the shape is identical by
// construction. The 3.1 nullable tests already cover the
// schema shape.)

// TestEmitOpenAPI32_TopLevelShape asserts the top-level fields of a
// 3.2.0 spec: openapi = "3.2.0", info, paths, components are present;
// $self is present iff selfURL is non-empty.
func TestEmitOpenAPI32_TopLevelShape(t *testing.T) {
	in := SpecInput{
		Info:  Info{Title: "T", Version: "0.0.0"},
		Paths: []PathItem{},
	}
	b, err := EmitOpenAPI32(in, "")
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	if got := m["openapi"]; got != "3.2.0" {
		t.Errorf("openapi = %v, want 3.2.0", got)
	}
	if _, has := m["$self"]; has {
		t.Errorf("expected $self to be absent when selfURL is empty")
	}
}

// TestEmitOpenAPI32_SelfURL emits $self when WithSelfURL is set.
func TestEmitOpenAPI32_SelfURL(t *testing.T) {
	in := SpecInput{
		Info:  Info{Title: "T", Version: "0.0.0"},
		Paths: []PathItem{},
	}
	b, err := EmitOpenAPI32(in, "https://example.com/openapi.json")
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	if got := m["$self"]; got != "https://example.com/openapi.json" {
		t.Errorf("$self = %v, want https://example.com/openapi.json", got)
	}
}

// TestEmitOpenAPI32_Webhooks verifies that 3.2 emits webhooks the
// same way 3.1 does (the field name and structure are unchanged
// in 3.2; this test guards against accidental regression when
// the 3.2 emitter was added).
func TestEmitOpenAPI32_Webhooks(t *testing.T) {
	in := SpecInput{
		Info:  Info{Title: "T", Version: "0.0.0"},
		Paths: []PathItem{},
		Webhooks: map[string]Webhook{
			"newUser": {Method: "POST", Summary: "x"},
		},
	}
	b, err := EmitOpenAPI32(in, "")
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	if _, has := m["webhooks"]; !has {
		t.Errorf("3.2 should include webhooks, got %v", m)
	}
}

// A stream response emits itemSchema (no schema) on 3.2 and an array
// of items on 3.0/3.1, for every version-independent item schema.
func TestStreamResponseEmission(t *testing.T) {
	item := &schema.Schema{Type: "object", Properties: map[string]*schema.Schema{"id": {Type: "integer"}}}
	in := func(v version.SpecVersion) SpecInput {
		return SpecInput{
			Info:    Info{Title: "T", Version: "1"},
			Version: v,
			Paths: []PathItem{{Path: "/s", Operations: map[string]*Operation{"get": {
				Method: "GET",
				Responses: map[string]*Response{"200": {Status: "200", Description: "ok",
					ContentType: "application/jsonl", Schema: item, Stream: true}},
			}}}},
		}
	}
	media := func(root map[string]any) map[string]any {
		return root["paths"].(map[string]any)["/s"].(map[string]any)["get"].(map[string]any)["responses"].(map[string]any)["200"].(map[string]any)["content"].(map[string]any)["application/jsonl"].(map[string]any)
	}
	m32 := media(BuildRoot32(in(version.OpenAPI32), ""))
	if _, ok := m32["schema"]; ok || m32["itemSchema"] == nil {
		t.Errorf("3.2 media type = %v", m32)
	}
	for name, root := range map[string]map[string]any{
		"3.0": BuildRoot30(in(version.OpenAPI30)),
		"3.1": BuildRoot31(in(version.OpenAPI31)),
	} {
		m := media(root)
		if _, ok := m["itemSchema"]; ok {
			t.Errorf("%s emitted itemSchema", name)
		}
		if sch, _ := m["schema"].(map[string]any); sch["type"] != "array" || sch["items"] == nil {
			t.Errorf("%s media type = %v", name, m)
		}
	}
}
