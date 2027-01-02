package redocemb

import (
	"crypto/sha512"
	"encoding/base64"
	"encoding/json"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path"
	"path/filepath"
	"testing"
)

// redocJSHash is the sha384 hash of the vendored
// assets/redoc.standalone.js, verified byte-identical to
// bundles/redoc.standalone.module.js in the redoc@3.5.0 npm tarball (and
// to the pinned jsDelivr URL). It matches redocSRIHash in ui/redoc.
const redocJSHash = "sha384-Wx7CslRQb4ktwqZ+0JGnEaD46QjSD3UiXqQrBGb52BzHF83e8Vs1jodxyshDOMqK"

func sri384(data []byte) string {
	sum := sha512.Sum384(data)
	return "sha384-" + base64.StdEncoding.EncodeToString(sum[:])
}

// TestEmbeddedAssetIntegrity pins the vendored bundle bytes to the
// published npm release. A missing or tampered asset is a hard
// failure, never a skip: the module ships the bundle in-repo.
func TestEmbeddedAssetIntegrity(t *testing.T) {
	data, err := fs.ReadFile(assetsSubFS, "redoc.standalone.js")
	if err != nil {
		t.Fatalf("embedded redoc.standalone.js missing: %v (the bundle must be vendored in assets/)", err)
	}
	if got := sri384(data); got != redocJSHash {
		t.Fatalf("embedded redoc.standalone.js hash = %s, want %s (re-vendor from redoc@%s and update the pins)", got, redocJSHash, redocVersion)
	}
}

// TestNPMManifestParity keeps the vendored pin in lockstep with the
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
		t.Errorf("package.json pins redoc %q but ui/redocemb pins %q; a Dependabot bump requires updating the Go version constant, the SRI hashes, and the vendored bundle", got, redocVersion)
	}
}

// TestEmbeddedAssetsAreAllServedWithExplicitTypes guards against a
// future bundle sync adding a file (chunk, stylesheet) whose type is
// left to the host's MIME table.
func TestEmbeddedAssetsAreAllServedWithExplicitTypes(t *testing.T) {
	entries, err := fs.ReadDir(assetsSubFS, ".")
	if err != nil {
		t.Fatal(err)
	}
	handler := AssetHandler()
	for _, e := range entries {
		rr := httptest.NewRecorder()
		handler.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/"+e.Name(), nil))
		want, ok := contentTypes[path.Ext(e.Name())]
		if !ok {
			t.Errorf("assets/%s has no explicit content type in contentTypes", e.Name())
			continue
		}
		if got := rr.Header().Get("Content-Type"); rr.Code != 200 || got != want {
			t.Errorf("GET /%s = %d %q, want 200 %q", e.Name(), rr.Code, got, want)
		}
	}
}
