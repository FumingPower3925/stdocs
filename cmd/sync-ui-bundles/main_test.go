package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha512"
	"encoding/base64"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSRI384(t *testing.T) {
	// sha384("") is a well-known constant.
	const want = "sha384-OLBgp1GsljhM2TJ+sbHjaiH9txEUvgdDTAzHv2P24donTt6/529l+9Ua0vFImLlb"
	if got := sri384(nil); got != want {
		t.Errorf("sri384(nil) = %s, want %s", got, want)
	}
}

func TestParseManifest(t *testing.T) {
	m, err := parseManifest([]byte(`{"devDependencies":{"redoc":"2.5.4","typescript":"7.0.2"}}`))
	if err != nil {
		t.Fatal(err)
	}
	if m["redoc"] != "2.5.4" || len(m) != 2 {
		t.Errorf("got %v", m)
	}
	if _, err := parseManifest([]byte(`{`)); err == nil {
		t.Error("want error for malformed JSON")
	}
}

func TestRewrite(t *testing.T) {
	src := `// pinned to 2.5.4 (not 12.5.40, 2.5.4.1 or v2.5.41)
const redocVersion = "2.5.4"
// url redoc@2.5.4/bundles
const h = "sha384-old"
`
	got := rewrite(src, "2.5.4", "2.6.0", map[string]string{"sha384-old": "sha384-new"})
	want := `// pinned to 2.6.0 (not 12.5.40, 2.5.4.1 or v2.5.41)
const redocVersion = "2.6.0"
// url redoc@2.6.0/bundles
const h = "sha384-new"
`
	if got != want {
		t.Errorf("rewrite:\n got %q\nwant %q", got, want)
	}
	if rewrite(src, "2.5.4", "2.5.4", nil) != src {
		t.Error("same version, no hashes must be a no-op")
	}
}

func TestVerifyIntegrity(t *testing.T) {
	data := []byte("tarball")
	sum := sha512.Sum512(data)
	ok := "sha512-" + base64.StdEncoding.EncodeToString(sum[:])
	if err := verifyIntegrity(data, ok); err != nil {
		t.Errorf("valid integrity rejected: %v", err)
	}
	if err := verifyIntegrity([]byte("other"), ok); err == nil {
		t.Error("tampered tarball accepted")
	}
	if err := verifyIntegrity(data, "sha1-abc"); err == nil {
		t.Error("non-sha512 integrity accepted")
	}
}

func makeTarball(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(zw)
	for name, body := range files {
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: int64(len(body)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(tw, body); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestExtract(t *testing.T) {
	tgz := makeTarball(t, map[string]string{
		"package/a.js":        "A",
		"package/dist/b.js":   "B",
		"package/ignored.txt": "x",
		"../escape/a.js":      "evil",
	})
	got, err := extract(tgz, []string{"a.js", "dist/b.js"})
	if err != nil {
		t.Fatal(err)
	}
	if string(got["a.js"]) != "A" || string(got["dist/b.js"]) != "B" || len(got) != 2 {
		t.Errorf("got %v", got)
	}
	if _, err := extract(tgz, []string{"missing.js"}); err == nil {
		t.Error("missing file must be an error")
	}
}

func TestCurrentVersion(t *testing.T) {
	f := filepath.Join(t.TempDir(), "x.go")
	os.WriteFile(f, []byte("package x\n\nconst swaggerUIVersion = \"5.36.0\"\n"), 0o644)
	if v, err := currentVersion(f); err != nil || v != "5.36.0" {
		t.Errorf("got %q, %v", v, err)
	}
	os.WriteFile(f, []byte("package x\n"), 0o644)
	if _, err := currentVersion(f); err == nil {
		t.Error("want error when no constant")
	}
}

// fakeWorld builds a repository fixture pinned at version 1.0.0 of the
// bundles plus a registry and CDN serving version 2.0.0.
type fakeWorld struct {
	root string
	srv  *httptest.Server
	cdn  map[string]string // request path -> body
}

func newFakeWorld(t *testing.T, cdnSkew bool) *fakeWorld {
	t.Helper()
	w := &fakeWorld{root: t.TempDir(), cdn: map[string]string{}}
	mux := http.NewServeMux()
	meta := map[string]http.HandlerFunc{}
	var manifest strings.Builder
	manifest.WriteString(`{"devDependencies":{`)
	for i, b := range bundles {
		if i > 0 {
			manifest.WriteString(",")
		}
		fmt.Fprintf(&manifest, "%q:%q", b.pkg, "2.0.0")

		files := map[string]string{}
		for _, a := range b.files {
			body := "new:" + b.dir + ":" + a.src
			files["package/"+a.src] = body
			w.cdn["/npm/"+b.pkg+"@2.0.0/"+a.src] = body
			if cdnSkew {
				w.cdn["/npm/"+b.pkg+"@2.0.0/"+a.src] = body + "!"
			}
			old := "old:" + b.dir + ":" + a.src
			w.write(t, filepath.Join("ui", b.dir+"emb", "assets", a.dst), old)
		}
		tgz := makeTarball(t, files)
		sum := sha512.Sum512(tgz)
		integrity := "sha512-" + base64.StdEncoding.EncodeToString(sum[:])
		pkg, dir := b.pkg, b.dir
		meta[url.PathEscape(pkg)+"/2.0.0"] = func(rw http.ResponseWriter, r *http.Request) {
			fmt.Fprintf(rw, `{"version":"2.0.0","dist":{"integrity":%q,"tarball":"http://%s/tgz/%s"}}`, integrity, r.Host, dir)
		}
		mux.HandleFunc("/tgz/"+dir, func(rw http.ResponseWriter, _ *http.Request) { rw.Write(tgz) })

		// Go pins at 1.0.0 carrying the old hashes.
		var hashes []string
		for _, a := range b.files {
			hashes = append(hashes, sri384([]byte("old:"+b.dir+":"+a.src)))
			_ = a
		}
		w.write(t, filepath.Join("ui", b.dir, b.dir+".go"),
			fmt.Sprintf("package x\n\nconst %sVersion = \"1.0.0\"\n// pin %s\n", b.dir, strings.Join(hashes, " ")))
		w.write(t, filepath.Join("ui", b.dir+"emb", b.dir+"emb.go"),
			"package y\n\n// pinned to 1.0.0\n")
	}
	manifest.WriteString("}}")
	w.write(t, "package.json", manifest.String())
	mux.HandleFunc("/", func(rw http.ResponseWriter, r *http.Request) {
		if h, ok := meta[strings.TrimPrefix(r.URL.EscapedPath(), "/")]; ok {
			h(rw, r)
			return
		}
		http.NotFound(rw, r)
	})
	mux.HandleFunc("/npm/", func(rw http.ResponseWriter, r *http.Request) {
		body, ok := w.cdn[r.URL.Path]
		if !ok {
			http.NotFound(rw, r)
			return
		}
		io.WriteString(rw, body)
	})
	w.srv = httptest.NewServer(mux)
	t.Cleanup(w.srv.Close)
	return w
}

func (w *fakeWorld) write(t *testing.T, rel, body string) {
	t.Helper()
	p := filepath.Join(w.root, rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func (w *fakeWorld) cfg(check bool) (config, *bytes.Buffer) {
	var out bytes.Buffer
	return config{root: w.root, registry: w.srv.URL, cdn: w.srv.URL, check: check, client: w.srv.Client(), out: &out}, &out
}

func snapshot(t *testing.T, root string) map[string]string {
	t.Helper()
	m := map[string]string{}
	filepath.Walk(root, func(p string, fi os.FileInfo, err error) error {
		if err == nil && !fi.IsDir() {
			b, _ := os.ReadFile(p)
			m[p] = string(b)
		}
		return nil
	})
	return m
}

func TestRunCheckChangesNothingAndFails(t *testing.T) {
	w := newFakeWorld(t, false)
	before := snapshot(t, w.root)
	cfg, out := w.cfg(true)
	if err := run(cfg); err == nil || !strings.Contains(err.Error(), "out of sync") {
		t.Fatalf("run(-check) = %v, want out-of-sync error", err)
	}
	if !strings.Contains(out.String(), "out of sync: ui/scalar/scalar.go") {
		t.Errorf("output lacks the stale file:\n%s", out)
	}
	after := snapshot(t, w.root)
	for k, v := range before {
		if after[k] != v {
			t.Errorf("-check modified %s", k)
		}
	}
}

func TestRunUpdatesThenCheckPasses(t *testing.T) {
	w := newFakeWorld(t, false)
	cfg, _ := w.cfg(false)
	if err := run(cfg); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(filepath.Join(w.root, "ui/scalaremb/assets/standalone.js"))
	if string(got) != "new:scalar:dist/browser/standalone.js" {
		t.Errorf("asset not updated: %q", got)
	}
	pin, _ := os.ReadFile(filepath.Join(w.root, "ui/scalar/scalar.go"))
	wantHash := sri384([]byte("new:scalar:dist/browser/standalone.js"))
	if !strings.Contains(string(pin), `= "2.0.0"`) || !strings.Contains(string(pin), wantHash) {
		t.Errorf("pin not rewritten:\n%s", pin)
	}
	emb, _ := os.ReadFile(filepath.Join(w.root, "ui/scalaremb/scalaremb.go"))
	if !strings.Contains(string(emb), "pinned to 2.0.0") {
		t.Errorf("emb version not rewritten:\n%s", emb)
	}
	cfg, _ = w.cfg(true)
	if err := run(cfg); err != nil {
		t.Errorf("-check after update = %v, want nil", err)
	}
}

func TestRunRejectsCDNMismatch(t *testing.T) {
	w := newFakeWorld(t, true)
	before := snapshot(t, w.root)
	cfg, _ := w.cfg(false)
	err := run(cfg)
	if err == nil || !strings.Contains(err.Error(), "jsDelivr bytes differ") {
		t.Fatalf("run = %v, want jsDelivr mismatch", err)
	}
	for k, v := range snapshot(t, w.root) {
		if before[k] != v {
			t.Errorf("a failed run modified %s", k)
		}
	}
}
