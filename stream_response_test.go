package stdocs

import (
	"net/http"
	"strings"
	"testing"
)

type streamEvent struct {
	ID   int    `json:"id"`
	Kind string `json:"kind"`
}

func buildStreamDoc(t *testing.T, v SpecVersion, ct string) map[string]any {
	t.Helper()
	m := New(WithTitle("T"), WithVersion(v))
	m.HandleFunc("GET /events", noop,
		WithStreamResponse(200, ct, streamEvent{}),
		WithResponseDescription(200, "Event stream"),
	)
	b, err := m.JSON()
	if err != nil {
		t.Fatal(err)
	}
	return jx(t, b)
}

func TestStreamResponse32EmitsItemSchema(t *testing.T) {
	for _, ct := range []string{"text/event-stream", "application/jsonl", "application/x-ndjson", "application/json-seq", "multipart/mixed"} {
		doc := buildStreamDoc(t, OpenAPI32, ct)
		mt := jget(t, doc, "paths", "/events", "get", "responses", "200", "content", ct).(map[string]any)
		if _, ok := mt["schema"]; ok {
			t.Errorf("%s: 3.2 stream must not carry schema: %v", ct, mt)
		}
		if got := jget(t, mt, "itemSchema", "$ref"); got != "#/components/schemas/streamEvent" {
			t.Errorf("%s: itemSchema = %v", ct, mt["itemSchema"])
		}
		if jget(t, doc, "components", "schemas", "streamEvent", "properties", "kind") == nil {
			t.Errorf("%s: item component not registered", ct)
		}
	}
}

func TestStreamResponseDownlevelIsArrayOfItems(t *testing.T) {
	for _, v := range []SpecVersion{OpenAPI30, OpenAPI31} {
		doc := buildStreamDoc(t, v, "application/jsonl")
		mt := jget(t, doc, "paths", "/events", "get", "responses", "200", "content", "application/jsonl").(map[string]any)
		if _, ok := mt["itemSchema"]; ok {
			t.Errorf("%s: itemSchema is a 3.2-only keyword: %v", v, mt)
		}
		if jget(t, mt, "schema", "type") != "array" ||
			jget(t, mt, "schema", "items", "$ref") != "#/components/schemas/streamEvent" {
			t.Errorf("%s: schema = %v", v, mt["schema"])
		}
		if jget(t, doc, "components", "schemas", "streamEvent") == nil {
			t.Errorf("%s: item component not registered", v)
		}
	}
}

func TestStreamResponseLint(t *testing.T) {
	for v, want := range map[SpecVersion]bool{OpenAPI30: true, OpenAPI31: true, OpenAPI32: false} {
		m := New(WithTitle("T"), WithVersion(v))
		m.HandleFunc("GET /events", noop, WithStreamResponse(200, "text/event-stream", streamEvent{}))
		found := false
		for _, w := range m.Lint() {
			if w.Code == "stream-approximation" {
				found = true
			}
		}
		if found != want {
			t.Errorf("%s: stream-approximation = %v, want %v", v, found, want)
		}
	}
}

func TestStreamResponseReplacesAndIsReplaced(t *testing.T) {
	m := New(WithTitle("T"), WithVersion(OpenAPI32))
	m.HandleFunc("GET /a", noop,
		WithStreamResponse(200, "application/jsonl", streamEvent{}),
		WithResponse(200, streamEvent{}),
	)
	m.HandleFunc("GET /b", noop,
		WithResponse(200, streamEvent{}),
		WithStreamResponse(200, "application/jsonl", streamEvent{}),
	)
	m.HandleFunc("GET /c", noop,
		WithStreamResponse(200, "application/jsonl", streamEvent{}),
		WithRawResponse(200, "text/plain"),
	)
	b, err := m.JSON()
	if err != nil {
		t.Fatal(err)
	}
	doc := jx(t, b)
	a := jget(t, doc, "paths", "/a", "get", "responses", "200", "content", "application/json").(map[string]any)
	if a["schema"] == nil || a["itemSchema"] != nil {
		t.Errorf("WithResponse after stream must restore a plain body: %v", a)
	}
	if jget(t, doc, "paths", "/b", "get", "responses", "200", "content", "application/jsonl", "itemSchema") == nil {
		t.Errorf("stream after WithResponse must win")
	}
	c := jget(t, doc, "paths", "/c", "get", "responses", "200", "content", "text/plain").(map[string]any)
	if c["itemSchema"] != nil || jget(t, c, "schema", "type") != "string" {
		t.Errorf("raw after stream must win: %v", c)
	}
}

func TestStreamResponseMisuse(t *testing.T) {
	cases := map[string]func(){
		"bad status":       func() { WithStreamResponse(99, "text/event-stream", streamEvent{}) },
		"empty type":       func() { WithStreamResponse(200, "", streamEvent{}) },
		"not a media type": func() { WithStreamResponse(200, "jsonl", streamEvent{}) },
		"nil item":         func() { WithStreamResponse(200, "text/event-stream", nil) },
		"slash only":       func() { WithStreamResponse(200, "/", streamEvent{}) },
		"no subtype":       func() { WithStreamResponse(200, "text/", streamEvent{}) },
		"no type":          func() { WithStreamResponse(200, "/event-stream", streamEvent{}) },
		"padded":           func() { WithStreamResponse(200, " text/event-stream ", streamEvent{}) },
		"extra slash":      func() { WithStreamResponse(200, "a/b/c", streamEvent{}) },
		"slash in param":   func() { WithStreamResponse(200, "foo; a=b/c", streamEvent{}) },
	}
	for name, f := range cases {
		func() {
			defer func() {
				r := recover()
				if s, _ := r.(string); !strings.HasPrefix(s, "stdocs: WithStreamResponse") {
					t.Errorf("%s: panic = %v", name, r)
				}
			}()
			f()
		}()
	}
	WithStreamResponse(0, "text/event-stream", streamEvent{}) // default response is allowed
}

func TestDriftWarnStreamResponse(t *testing.T) {
	mux := New(WithTitle("T"))
	serve := func(ct string) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", ct)
			w.Write([]byte("data: x\n\n"))
		}
	}
	mux.HandleFunc("GET /sse", serve("text/event-stream; charset=utf-8"), WithStreamResponse(200, "text/event-stream", streamEvent{}))
	mux.HandleFunc("GET /jsonl", serve("application/jsonl"), WithStreamResponse(200, "application/jsonl", streamEvent{}))
	mux.HandleFunc("GET /drift", serve("application/x-ndjson"), WithStreamResponse(200, "application/jsonl", streamEvent{}))

	logf, warnings := collectWarnings()
	h := DriftWarn(mux, logf, DriftSampleBodies())
	driftGet(h, "/sse")
	driftGet(h, "/jsonl")
	driftGet(h, "/drift")
	got := warnings()
	if len(got) != 1 || !strings.Contains(got[0], "GET /drift") || !strings.Contains(got[0], "application/jsonl") {
		t.Fatalf("warnings = %q, want exactly the jsonl/ndjson mismatch", got)
	}
}

func TestStreamResponseKeepsParametersAndMediaTypeIdentity(t *testing.T) {
	m := New(WithTitle("T"), WithVersion(OpenAPI32))
	m.HandleFunc("GET /e", noop, WithStreamResponse(200, "text/event-stream; charset=utf-8", streamEvent{}))
	b, err := m.JSON()
	if err != nil {
		t.Fatal(err)
	}
	if jget(t, jx(t, b), "paths", "/e", "get", "responses", "200", "content", "text/event-stream; charset=utf-8", "itemSchema") == nil {
		t.Errorf("parameterized stream media type lost")
	}

	// Clearing or malforming a stream's media type panics instead of
	// emitting a broken content key; a valid override still works.
	for _, bad := range []string{"", "jsonl", " application/jsonl"} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("WithResponseContentType(%q) on a stream must panic", bad)
				}
			}()
			r := &route{op: &Operation{}}
			WithStreamResponse(200, "text/event-stream", streamEvent{})(r)
			WithResponseContentType(200, bad)(r)
		}()
	}
	r := &route{op: &Operation{}}
	WithStreamResponse(200, "text/event-stream", streamEvent{})(r)
	WithResponseContentType(200, "application/jsonl")(r)
	if got := r.op.Responses["200"].ContentType; got != "application/jsonl" {
		t.Errorf("content type = %q", got)
	}
}

// The built-in docs page falls back to itemSchema so streamed 3.2
// responses still render a body example.
func TestDefaultUIReadsItemSchema(t *testing.T) {
	if !strings.Contains(defaultUIDoc, "content[ct].schema||content[ct].itemSchema") {
		t.Error("default UI must fall back to itemSchema for 3.2 stream bodies")
	}
}

func TestStreamResponseBeatsFallbackResponse(t *testing.T) {
	m := New(WithTitle("T"), WithVersion(OpenAPI32))
	m.HandleFunc("GET /events", noop,
		WithStreamResponse(200, "text/event-stream", streamEvent{}),
		WithFallbackResponse(200, map[string]string{}),
		WithFallbackResponse(500, streamEvent{}),
	)
	b, err := m.JSON()
	if err != nil {
		t.Fatal(err)
	}
	doc := jx(t, b)
	ok := jget(t, doc, "paths", "/events", "get", "responses", "200", "content").(map[string]any)
	if len(ok) != 1 || ok["text/event-stream"] == nil {
		t.Errorf("200 content = %v, want only the declared text/event-stream stream", ok)
	}
	if jget(t, doc, "paths", "/events", "get", "responses", "500", "content", "application/json") == nil {
		t.Error("500 fallback missing")
	}
}
