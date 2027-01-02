# Migrating to stdocs

Four guides for the most common starting points. Each is a mapping
table plus the workflow differences worth knowing — the [package
reference](https://pkg.go.dev/github.com/FumingPower3925/stdocs) has
the full detail on every option.

## Coming from swaggo/swag

stdocs replaces the annotation comments and the `swag init` step: the
route registration itself is the source of truth, the spec is
generated at runtime (or exported with `mux.JSON()`), and nothing is
committed or regenerated.

| swag annotation | stdocs equivalent |
| --- | --- |
| `@Summary Get a user` | `stdocs.Summary("Get a user")` — or nothing: the handler's function name infers one |
| `@Description ...` | `stdocs.Description("...")` |
| `@Tags users` | `stdocs.Tags("users")` — or nothing: the first non-version path segment infers one (mux-wide style: `WithTagFunc`) |
| `@ID get-user` | `stdocs.OperationID("get-user")` (mux-wide style: `WithOperationIDFunc`) |
| `@Param id path string true "User ID"` | nothing — path params come from the `{id}` pattern wildcard |
| `@Param limit query int false "Page size" minimum(1) maximum(100) default(20)` | `stdocs.QueryParam("limit", "integer", "Page size", stdocs.ParamMinimum(1), stdocs.ParamMaximum(100), stdocs.ParamDefault(20))` — or a `WithParams` struct with `minimum:"1" maximum:"100" default:"20"` tags |
| `@Param severity query []string false "Filter" Enums(info, low, high)` | `stdocs.QueryParam("severity", "array", "Filter", stdocs.ParamItems("string", stdocs.ItemEnum("info", "low", "high")))` — or a `WithParams` struct field `Severity []string \`query:"severity" enum:"info,low,high"\`` |
| `@Accept json` | the default; `stdocs.WithBodyContentType` overrides |
| `@Produce json` | the default; `stdocs.WithResponseContentType` overrides |
| `@Success 200 {object} model.User` | `stdocs.WithResponse(200, User{})` |
| `@Failure 404 {object} model.APIError` | `stdocs.WithResponse(404, APIError{})` — shared errors once via `stdocs.WithDefaultResponse` |
| `@Router /users/{id} [get]` | the registration: `mux.HandleFunc("GET /users/{id}", ...)` — it cannot drift |
| `@Security BearerAuth` | `stdocs.WithSecurity("bearerAuth")` |
| `@securityDefinitions.apikey` block | `stdocs.WithBearerAuth` / `WithBasicAuth` / `WithAPIKeyAuth` / `WithOAuth2Auth` |
| `@title`, `@version`, `@contact.*`, `@license.*` | `stdocs.WithTitle`, `WithAPIVersion`, `WithContact`, `WithLicense` / `WithSPDXLicense` |
| `example:"..."` struct tags | the same tag, parsed per field type |
| `swaggertype:"string"` | `openapi:"type=string"` |
| `swaggerignore:"true"` | `openapi:"-"` |
| `format:"email"` | the same tag |

Workflow differences: there is no CLI and no generated `docs/`
package — delete both; the spec serves at `/docs/openapi.json` at
runtime; for a committed artifact (PR diffing, client generation),
use the golden-file pattern from the package reference's "Using the
spec downstream" section. Output is OpenAPI 3.0.4/3.1.2/3.2.0
(selectable), not Swagger 2.0.

## Coming from FastAPI

The `/docs` experience carries over: register routes, get interactive
documentation. What FastAPI derives from type hints at runtime,
stdocs reads from struct tags and route opts — and validation stays
your handler's job (see "Scope and non-goals" in the reference).

| FastAPI | stdocs |
| --- | --- |
| `@app.get("/tasks/{id}")` | `mux.HandleFunc("GET /tasks/{id}", getTask)` |
| `response_model=Task` | `stdocs.WithResponse(200, Task{})` |
| `status_code=201` | `stdocs.WithResponse(201, Task{})` |
| `Field(ge=1, le=5, default=3)` | `minimum:"1" maximum:"5" default:"3"` struct tags |
| `Field(min_length=1, pattern=r"...")` | `minLength:"1" pattern:"..."` |
| `Literal["a", "b"]` / `Enum` | `enum:"a,b"` |
| `Query(default=20, ge=1)` parameters | a `WithParams` struct: `Limit int \`query:"limit" default:"20" minimum:"1"\`` |
| `list[Literal["a", "b"]]` query parameters | `Severity []string \`query:"severity" enum:"a,b"\`` — the scalar constraints describe the elements, emitting `items.enum` |
| `Header()` / `Cookie()` parameters | `header:"X-Trace-Id"` / `cookie:"session"` tags in the same struct |
| `tags=["tasks"]`, router prefixes | `stdocs.Tags(...)`; reusable bundles via `stdocs.Opts(...)`; public prefixes via `stdocs.WithPathPrefix` |
| `responses={500: {"model": Error}}` shared errors | `stdocs.WithDefaultResponse(500, APIError{})`, once per mux |
| `Depends(oauth2_scheme)` | `stdocs.WithBearerAuth(...)` + `stdocs.WithSecurity(...)` — enforcement is your middleware |
| automatic 422 documentation | not generated: stdocs documents what you declare; the automatic 401 on secured routes is the analogous nicety |
| Swagger UI at `/docs` | the built-in page, or `ui/swaggerui` / `ui/scalar` / `ui/redoc` / `ui/stoplight` |

What stays manual in Go: request body decoding (`json.NewDecoder`),
validation, and auth middleware. `stdocs.DriftWarn` helps notice when
the handlers and the document disagree during development.

## Coming from huma or another typed-handler framework

Teams usually move this direction to get back to plain
`http.HandlerFunc` and zero dependencies. The trade is explicit:
typed-handler frameworks *enforce* the contract at runtime; stdocs
*documents* it and leaves enforcement to your code.

| Typed-handler concept | stdocs equivalent |
| --- | --- |
| operation registration structs | `RouteOpt` values on `HandleFunc` |
| input struct with validation tags | the same struct shapes: constraint tags document (but do not enforce) the rules |
| output struct → response schema | `stdocs.WithResponse(status, T{})` |
| error model (RFC 7807 etc.) | your own error type + `stdocs.WithDefaultResponse` |
| middleware reading the matched operation | no equivalent — the mux is a plain `*http.ServeMux` and exposes no per-request operation metadata; `stdocs.FromDocs` covers only the narrower case of identifying docs-console traffic |
| `$ref` naming control | a `SchemaName() string` method on the type |

Keep the framework's validation semantics in your handlers (or a
validation library) — the constraint tags describe the same rules to
consumers, and `DriftWarn` plus the golden-file test keep the
document honest while you migrate route by route: both stacks can
serve side by side under one `http.ServeMux` during the transition.

## Retrofitting an existing API

Adding stdocs to a grown codebase is an additive diff: handlers and
middleware keep their signatures, and the stdocs-referencing lines
concentrate where routes are registered. The patterns that carry a
real retrofit:

**Doc-only mirror types.** Handlers that decode anonymous structs or
build `map[string]any` responses need named types for `WithBody`/
`WithResponse`. Collect them in a `docs.go` next to the registration
— zero runtime effect, one reviewable file. The mirror can drift from
the handler the same way any documentation can; `stdocs.DriftWarn`
catches status and content-type divergence in development, and the
golden-file test (reference: "Using the spec downstream") makes any
spec change reviewable in PRs.

**Upgrading from v0.4.0 with an embedded UI.** `Mount` now registers
the `_assets` route itself; the manual
`mux.Handle("GET /docs/_assets/", ...)` line from the old example is
redundant and can be deleted (Mount tolerates it either way).

**Upgrading to v0.6.1 — clean output is now the default.** The
generated document no longer carries the `Generated from Go type ...`
descriptions or the `x-stdocs-type`/`x-stdocs-warning` annotation
extensions (`x-stdocs-additionalOperations` stays — it is how
custom-method routes appear on 3.0/3.1). If you commit the spec as a
golden file, expect a one-time diff dropping those; if you relied on
the annotations (e.g. reading `x-stdocs-type` to see which Go types
were untypeable), add `WithCleanOutput(false)` to keep them.

**Upgrading DriftWarn to v0.5.0.** Drift logs get more accurate, so
expect them to change on upgrade: body sampling now looks one level
into list rows (`orders[].fee_cents`) and into array bodies, statuses
covered only by a `default` entry get its media-type contract
checked, and a body of the wrong top-level JSON kind — the classic
literal-null 200 — warns once as `body-kind-mismatch` instead of
producing a false missing-field warning per key. One class of
warnings disappears: the ServeMux's own canonicalization redirects
(`/sub` hitting a `GET /sub/` registration) are no longer attributed
to the route, since its handler never ran. New warnings on upgrade
mean the divergence was already being served; `stdocs.DriftNotify`
turns the same findings into structured input for a CI gate.

**Docs behind auth middleware.** `Mount` registers the docs on the
mux itself, so blanket auth middleware guards the docs page too. Skip
the docs prefix in the middleware when the docs should stay open —
the reference's "Mounting and toggling" section shows the pattern.

**Raw and file responses.** CSV exports, plain-text errors, and
downloads document in one opt:

```go
stdocs.WithRawResponse(200, "text/csv"),
stdocs.WithResponseHeader(200, "Content-Disposition", "string", "attachment; filename=export.csv"),
```

**List-row subsets.** When summaries repeat half of a canonical model
(`StationSummary` next to `Station`), share the common fields through
an embedded core instead of re-declaring them — the reference's
"Composing view types" passage (under Field tags) shows the pattern
and why a doc-only subset helper deliberately does not exist.

**Generic envelopes.** A `ListPage[T]` wrapper documents naturally;
give each instantiation a deliberate component name with a
`SchemaName` method when the simplified automatic one
(`ListPage_Shipment`) is not what your consumers should see.

**Inconsistent error shapes.** Different handler eras with different
error bodies document honestly: declare the dominant shape once with
`stdocs.WithDefaultResponse`, and give each era its own
`stdocs.WithFallbackResponse` inside an `stdocs.Opts` bundle — route
fallbacks beat the mux default, explicit declarations beat both. A
plain-text era bundles the same way with
`stdocs.WithFallbackRawResponse(404, "text/plain; charset=utf-8")`.
Include a status-0 fallback in each bundle (`WithFallbackResponse(0,
EraError{})` or its raw twin): without it, the era's routes carry the
mux-wide default entry as their documented catch-all — the wrong
era's shape.

**Same-named types across packages.** `handlers.Stats` and
`store.Stats` collide on the component name; the second takes a
`Stats_2` suffix and `Lint` flags it (`name-collision`). Two one-line
`SchemaName` methods give both deliberate names.

**Keeping it honest in CI.** The golden-file test plus a
`Lint` gate (allow-listing accepted findings by `Warning.Code`)
turns the retrofit's documentation debt into a visible, reviewable
list instead of silent rot.

## Upgrading the Redoc UI from Redoc 2 to Redoc 3

`ui/redoc` and `ui/redocemb` now ship Redoc 3 (3.5.0) instead of Redoc
2.5.4. The Go entry points are unchanged (`redoc.WithUI()`,
`redocemb.WithUI()`, `WithConfiguration`, `AssetHandler`), but Redoc 3
changed how it is loaded, themed and configured, and three things need
your attention.

**Theming: the `theme` option is gone, use CSS variables.** Redoc 3 no
longer reads the Redoc 2 `theme` object (colors, typography, sidebar,
...). It is themed with CSS custom properties, so
`WithConfiguration(map[string]any{"theme": ...})` now **panics at
startup** with a message pointing at `WithCSSVariables`, rather than being
silently ignored. Replace it with the new `WithCSSVariables`, available in both
packages:

```go
// Redoc 2
redoc.WithUI(redoc.WithConfiguration(map[string]any{
    "theme": map[string]any{"colors": map[string]any{"primary": map[string]any{"main": "#7c3aed"}}},
}))

// Redoc 3
redoc.WithUI(redoc.WithCSSVariables(map[string]string{
    "--text-color-primary": "#1a1a2e",
    "--bg-color":           "#fafafa",
}))
```

The names are Redoc's own custom properties (see the [Redoc CSS
variables reference](https://redocly.com/docs/platform/branding/css-variables)),
and there is no one-to-one translation of the old `theme` tree. Names
must start with `--` and contain only letters, digits, `-` and `_`;
values must be non-empty and free of control characters and `; { } < >`
and backslash — anything else panics. The variables are set on the page's
root element through the CSSOM, so they need no CSP relaxation. Other
`WithConfiguration` options keep working (`hideDownloadButton`,
`disableSearch`, `expandResponses`, `sortPropsAlphabetically`, ...);
check the [Redoc 3 options](https://redocly.com/docs/redoc/config) for
any you rely on.

**Telemetry is off by default.** Redoc 3 sends anonymous usage data to
`otel.cloud.redocly.com` unless told not to. stdocs sets
`disableTelemetry: true` so the page keeps making no third-party
connection (the CSP's `connect-src 'self'` would block it anyway and
log errors). It is a plain default: `WithConfiguration(map[string]any{
"disableTelemetry": false})` re-enables it, and you must then also allow
that host with `stdocs.WithCSP`.

**Loading and CSP: one ES module.** Redoc 3 is a single self-contained
ES module (`redoc.standalone.module.js`, ~2.5 MB, which carries its own styles)
instead of a classic script that defined a global `Redoc`.

- `ui/redoc` declares the pinned jsDelivr URL in an inline
  `<script type="importmap">` whose `"integrity"` table carries the sha384
  SRI hash, and an inline `<script type="module">` does
  `import { init } from "redoc"` through that map, so every fetch of the
  module is verified and the browser only runs bytes matching the pin. (A
  `<link rel="modulepreload" integrity=...>` alone verifies only the
  preload fetch, so it is kept just as a hint.) Browsers without
  import-map integrity support load the module unverified, as they would
  any script without SRI.
- `ui/redocemb` serves the module from `_assets/redoc.standalone.js`
  (relative, so it works under any `WithDocsPrefix` or reverse-proxy
  prefix) with an explicit `Content-Type: text/javascript; charset=utf-8`
  and `X-Content-Type-Options: nosniff`, independent of the host's MIME
  table. The embedded bundle grows from ~1.1 MB to ~2.5 MB in your binary.
- The default CSP is rewritten for it: browsers enforce `script-src` on
  the import map, so for `ui/redoc` both the import map and the inline
  module initializer are pinned by `sha256` (the import map's hash is
  computed from its text when the package initialises, so a version bump
  cannot leave it stale), `style-src` no longer names jsDelivr (Redoc's
  CSS is inside the module), `worker-src blob:` is dropped (Redoc 3 uses
  no Web Worker), and `style-src` still has `'unsafe-inline'` because
  Redoc 3 injects `<style>` elements at runtime. `script-src` has no
  `'unsafe-inline'` or `'unsafe-eval'`. If you replaced the policy with
  `stdocs.WithCSP`, copy the hashes from the new default (or recompute
  them) and remove `worker-src blob:` if you added it only for Redoc.
- The "API docs by" attribution logo is fetched by Redoc 3 from
  `cdn.redoc.ly`. The default CSP does not allow it, so the browser logs
  one blocked image request and Redoc hides the logo (the label stays).
  Allow `img-src https://cdn.redoc.ly` via `WithCSP` if you want it.

**Page layout.** Redoc 3 has a new UI. In the default three-panel layout
a tag's operations render once its sidebar section is open (deep link
`/docs/#/<tag>`), not all at once. Custom code that scraped the Redoc 2
DOM or called the `Redoc` global will need updating.
