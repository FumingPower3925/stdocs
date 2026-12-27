package spec

import (
	"github.com/FumingPower3925/stdocs/internal/schema"
	"github.com/FumingPower3925/stdocs/internal/version"
)

// Info holds the values for the OpenAPI top-level "info" object.
type Info struct {
	Title          string
	Version        string
	Description    string
	TermsOfService string
	Contact        *Contact
	License        *License
}

// Contact is the OpenAPI "contact" object.
type Contact struct {
	Name  string
	URL   string
	Email string
}

// License is the OpenAPI "license" object.
type License struct {
	Name string
	URL  string
	// Identifier is an SPDX license expression (3.1+; ignored on 3.0,
	// where the field does not exist). Mutually exclusive with URL
	// per the OpenAPI spec.
	Identifier string
}

// ExternalDocs is the OpenAPI "externalDocumentation" object, usable
// at the document, tag, and operation levels.
type ExternalDocs struct {
	URL         string
	Description string
}

// Server is the OpenAPI "server" object.
type Server struct {
	URL         string
	Description string
}

// TagDecl declares a top-level tag and its description. Tags attached to
// operations (via stdocs.Tags) are auto-collected; this type is for the
// optional extended description.
type TagDecl struct {
	Name         string
	Description  string
	ExternalDocs *ExternalDocs
}

// Param describes a single OpenAPI parameter (path, query, header, or cookie).
type Param struct {
	Name        string
	In          string // "path", "query", "header", "cookie"
	Required    bool
	Description string
	Schema      *schema.Schema
}

// Response describes one response in the OpenAPI "responses" map.
type Response struct {
	Status      string // e.g. "200", "404", "default"
	Description string
	Schema      *schema.Schema // optional body schema
	ContentType string         // defaults to "application/json"
	Headers     map[string]*schema.Schema
	// Example is the JSON-serialised example value for this response
	// (set via WithExample or WithResponseExample). nil means no
	// example is set. It is not serialized into the spec; the
	// emitter reads it from a parallel field.
	Example any
	// BodyDeclared records that the user explicitly declared this
	// entry's body (WithResponse, even with nil; WithRawResponse) —
	// distinguishing it from entries materialized by decorators,
	// which fallback/default bodies may still fill. Not serialized.
	BodyDeclared bool
	// RawBody records a WithRawResponse declaration so a later
	// WithResponse can undo the raw schema and content type (the two
	// opts replace each other in either order). Not serialized.
	RawBody bool
	// Stream records a WithStreamResponse declaration: Schema (and
	// BodyValue) then describe ONE item of a sequential media type,
	// not the whole body. Not serialized as such; the emitter renders
	// it as itemSchema on 3.2 and as an array of items on 3.0/3.1.
	Stream bool
	// BodyValue is the original Go value passed to WithResponse. It is
	// used internally to re-derive component schemas at spec-build
	// time. It is not serialized into the spec.
	BodyValue any
}

// RequestBody describes the request body of an operation.
type RequestBody struct {
	Description string
	Required    bool
	Schema      *schema.Schema
	ContentType string // defaults to "application/json"
	// Example is the JSON-serialised example value (set via
	// WithExample). nil means no example is set.
	Example any
	// BodyValue is the original Go value passed to WithBody. Used
	// internally to re-derive component schemas at spec-build time.
	BodyValue any
}

// Operation is a single method's worth of metadata for a route.
type Operation struct {
	Method      string
	Summary     string
	Description string
	Tags        []string
	OperationID string
	Deprecated  bool
	Parameters  []Param
	RequestBody *RequestBody
	Responses   map[string]*Response // status -> response
	// Security is the list of security requirements for this
	// operation. Each requirement is a map of scheme name to scopes.
	// An empty Security slice means "use the global security"; to
	// opt out of auth on a specific route, set NoSecurity to true
	// (which emits an empty `security: []` array — required by the
	// OpenAPI spec to override a globally-applied scheme).
	Security []SecurityRequirement
	// NoSecurity, when true, emits an empty `security` array on
	// this operation, overriding any global security requirement.
	// See WithNoSecurity in the root package.
	NoSecurity bool
	// ExternalDocs links to external documentation for this
	// operation.
	ExternalDocs *ExternalDocs
	// Hidden, when true, excludes the operation from the generated
	// document unconditionally. See Hidden in the root package.
	Hidden bool
	// Internal, when true, excludes the operation from the generated
	// document unless the mux policy shows internal routes
	// (WithInternal(true)); when shown, the operation carries an
	// "x-internal": true extension. See Internal in the root package.
	Internal bool
	// ResponseOrder tracks the order in which responses were added
	// to the Responses map. Used by WithExample to pick the
	// "most recent" response when no explicit status is given.
	ResponseOrder []string
	// Extensions is a map of x-* extension fields. These are
	// emitted directly onto the operation object. The reflector
	// uses this to surface warnings about non-standard method
	// names, custom status codes, etc. The map is never modified
	// by the emitter.
	Extensions map[string]any
}

// PathItem groups operations for a single path across HTTP methods.
// It also captures path-level parameters (e.g. shared path params).
type PathItem struct {
	Path       string
	Operations map[string]*Operation // method -> operation
	Parameters []Param               // path-level, shared across methods
}

// SpecInput is the input to an emitter. It is produced by the registry in
// spec.go; emitters below consume it and produce the OpenAPI JSON bytes.
type SpecInput struct {
	Info            Info
	Servers         []Server
	Tags            []TagDecl
	ExternalDocs    *ExternalDocs
	Paths           []PathItem
	Components      map[string]*schema.Schema
	Version         version.SpecVersion
	SecuritySchemes []NamedSecurityScheme
	GlobalSecurity  []SecurityRequirement
	Webhooks        map[string]Webhook
	// HasHooks records whether WithOpenAPI hooks are registered —
	// consumers of the model (tsgen) note that the served document
	// may differ from what the model describes.
	HasHooks bool
}
