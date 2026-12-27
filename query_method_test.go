package stdocs

import "testing"

type queryReq struct {
	Q string `json:"q"`
}

type queryRes struct {
	ID int `json:"id"`
}

// QUERY (safe, body-carrying search) keeps its request body, query
// parameters and responses: a first-class "query" Path Item key on
// 3.2, and the x-stdocs-additionalOperations extension (keyed
// "QUERY") on 3.0/3.1 so the document stays valid there.
func TestQueryMethodKeepsBodyParamsAndResponses(t *testing.T) {
	build := func(v SpecVersion) map[string]any {
		m := New(WithTitle("T"), WithVersion(v))
		m.HandleFunc("QUERY /search", noop,
			WithBody(queryReq{}),
			QueryParam("page", "integer", "page number"),
			WithResponse(200, []queryRes{}),
		)
		b, err := m.JSON()
		if err != nil {
			t.Fatal(err)
		}
		return jx(t, b)
	}
	check := func(t *testing.T, op map[string]any) {
		t.Helper()
		if jget(t, op, "requestBody", "content", "application/json", "schema", "$ref") != "#/components/schemas/queryReq" {
			t.Errorf("QUERY lost its request body: %v", op["requestBody"])
		}
		if jget(t, op, "parameters").([]any)[0].(map[string]any)["name"] != "page" {
			t.Errorf("QUERY lost its query parameter: %v", op["parameters"])
		}
		if jget(t, op, "responses", "200", "content", "application/json", "schema", "type") != "array" {
			t.Errorf("QUERY lost its response: %v", op["responses"])
		}
	}

	doc32 := build(OpenAPI32)
	check(t, jget(t, doc32, "paths", "/search", "query").(map[string]any))
	if _, ok := jget(t, doc32, "paths", "/search").(map[string]any)["additionalOperations"]; ok {
		t.Errorf("3.2 must not file QUERY under additionalOperations")
	}

	for _, v := range []SpecVersion{OpenAPI30, OpenAPI31} {
		doc := build(v)
		pi := jget(t, doc, "paths", "/search").(map[string]any)
		if pi["query"] != nil {
			t.Errorf("%s must not emit an illegal query Path Item key", v)
		}
		check(t, jget(t, pi, "x-stdocs-additionalOperations", "QUERY").(map[string]any))
	}
}

// A streaming response media type survives verbatim on every version.
func TestStreamingMediaTypesPassThrough(t *testing.T) {
	for _, v := range []SpecVersion{OpenAPI30, OpenAPI31, OpenAPI32} {
		m := New(WithTitle("T"), WithVersion(v))
		m.HandleFunc("GET /events", noop, WithRawResponse(200, "text/event-stream"))
		m.HandleFunc("GET /rows", noop,
			WithResponse(200, queryRes{}),
			WithResponseContentType(200, "application/jsonl"))
		b, err := m.JSON()
		if err != nil {
			t.Fatal(err)
		}
		doc := jx(t, b)
		if jget(t, doc, "paths", "/events", "get", "responses", "200", "content", "text/event-stream") == nil {
			t.Errorf("%s: text/event-stream response missing", v)
		}
		if jget(t, doc, "paths", "/rows", "get", "responses", "200", "content", "application/jsonl") == nil {
			t.Errorf("%s: application/jsonl response missing", v)
		}
	}
}
