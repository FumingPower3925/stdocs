package redoc

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestPinnedVersion prevents accidental un-pinning of the Redoc
// CDN version. Bumping the version requires also updating the
// SRI hash in redoc.go.
func TestPinnedVersion(t *testing.T) {
	if redocVersion != "3.5.0" {
		t.Errorf("redocVersion = %q, want 3.5.0 (re-run SRI hash update)", redocVersion)
	}
	wantURL := fmt.Sprintf("https://cdn.jsdelivr.net/npm/redoc@%s/bundles/redoc.standalone.module.js", redocVersion)
	// Redoc 3 is an ES module. Its SRI pin lives in an import map, which
	// makes the browser verify every fetch of the module (a preload
	// link's integrity alone covers only the preload fetch); the page
	// imports it through the map's "redoc" specifier.
	wantMap := `<script type="importmap">{"imports":{"redoc":"` + wantURL + `"},"integrity":{"` + wantURL + `":"` + redocSRIHash + `"}}</script>`
	if !strings.Contains(redocHTML, wantMap) {
		t.Errorf("redocHTML must contain the import map %s", wantMap)
	}
	if strings.Index(redocHTML, `type="importmap"`) > strings.Index(redocHTML, "modulepreload") {
		t.Error("the import map must precede the modulepreload link and every module script")
	}
	link := `<link rel="modulepreload" href="` + wantURL + `" integrity="` + redocSRIHash + `" crossorigin="anonymous">`
	if !strings.Contains(redocHTML, link) {
		t.Errorf("redocHTML must contain %s", link)
	}
	if !strings.Contains(redocHTML, `import { init } from "redoc";`) || strings.Contains(redocHTML, "import(") {
		t.Errorf("redocHTML must statically import the import-map specifier \"redoc\", never a bare dynamic import")
	}
	// The module initializer is pinned by hash in cspPolicy, so it must
	// not mention the version or the CDN: a bump would change the hash,
	// which cmd/sync-ui-bundles does not rewrite. Only the import map
	// (hash computed at init) and the preload link carry them.
	if strings.Count(redocHTML, "cdn.jsdelivr.net") != 3 || strings.Count(redocHTML, redocVersion) != 3 {
		t.Errorf("redocHTML must mention the CDN URL and version only in the import map (twice) and the preload link")
	}
	// Browsers enforce script-src on the import map: its hash must be in
	// the policy, computed from the very text the page embeds.
	sum := sha256.Sum256([]byte(importMap))
	if want := "'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'"; !strings.Contains(cspPolicy, want) {
		t.Errorf("cspPolicy lacks the import map hash %s: %s", want, cspPolicy)
	}
	if strings.Contains(cspPolicy, "style-src https://") {
		t.Errorf("Redoc 3 bundles its styles, so style-src needs no CDN host: %s", cspPolicy)
	}
}

// TestNPMManifestParity keeps the Go pin in lockstep with the
// repo-root package.json that Dependabot watches.
func TestNPMManifestParity(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "package.json"))
	if err != nil {
		t.Fatalf("read package.json: %v", err)
	}
	var manifest struct {
		DevDependencies map[string]string `json:"devDependencies"`
	}
	if err := json.Unmarshal(data, &manifest); err != nil {
		t.Fatalf("parse package.json: %v", err)
	}
	if got := manifest.DevDependencies["redoc"]; got != redocVersion {
		t.Errorf("package.json pins redoc %q but ui/redoc pins %q; a Dependabot bump requires updating the Go version constant, the SRI hashes, and the vendored bundle in ui/redocemb", got, redocVersion)
	}
}
