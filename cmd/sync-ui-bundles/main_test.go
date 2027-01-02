package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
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
		hashes := make([]string, 0, len(b.files))
		for _, a := range b.files {
			hashes = append(hashes, sri384([]byte("old:"+b.dir+":"+a.src)))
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
	return config{root: w.root, registry: w.srv.URL, cdn: w.srv.URL, check: check, client: w.srv.Client(), out: &out,
		tarballOK: func(*url.URL) error { return nil }}, &out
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
	if err := run(context.Background(), cfg); err == nil || !strings.Contains(err.Error(), "out of sync") {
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
	if err := run(context.Background(), cfg); err != nil {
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
	if err := run(context.Background(), cfg); err != nil {
		t.Errorf("-check after update = %v, want nil", err)
	}
}

func TestRunRejectsCDNMismatch(t *testing.T) {
	w := newFakeWorld(t, true)
	before := snapshot(t, w.root)
	cfg, _ := w.cfg(false)
	err := run(context.Background(), cfg)
	if err == nil || !strings.Contains(err.Error(), "jsDelivr bytes differ") {
		t.Fatalf("run = %v, want jsDelivr mismatch", err)
	}
	for k, v := range snapshot(t, w.root) {
		if before[k] != v {
			t.Errorf("a failed run modified %s", k)
		}
	}
}

// makeTarballEntries builds a tarball from explicit headers so tests
// can include symlinks, duplicates and oversized entries.
func makeTarballEntries(t *testing.T, entries []tar.Header, bodies []string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(zw)
	for i := range entries {
		h := entries[i]
		h.Size = int64(len(bodies[i]))
		if err := tw.WriteHeader(&h); err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(tw, bodies[i]); err != nil {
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

func TestExtractRejectsSymlinkAndDuplicate(t *testing.T) {
	link := makeTarballEntries(t,
		[]tar.Header{{Name: "package/a.js", Typeflag: tar.TypeSymlink, Linkname: "/etc/passwd"}}, []string{""})
	if _, err := extract(link, []string{"a.js"}); err == nil || !strings.Contains(err.Error(), "not a regular file") {
		t.Errorf("symlink: got %v", err)
	}
	dup := makeTarballEntries(t,
		[]tar.Header{
			{Name: "package/a.js", Typeflag: tar.TypeReg, Mode: 0o644},
			{Name: "package/a.js", Typeflag: tar.TypeReg, Mode: 0o644},
		}, []string{"1", "2"})
	if _, err := extract(dup, []string{"a.js"}); err == nil || !strings.Contains(err.Error(), "twice") {
		t.Errorf("duplicate: got %v", err)
	}
}

func TestExtractRejectsOversizeEntry(t *testing.T) {
	big := strings.Repeat("x", maxDownload+1)
	tgz := makeTarballEntries(t,
		[]tar.Header{{Name: "package/a.js", Typeflag: tar.TypeReg, Mode: 0o644}}, []string{big})
	if _, err := extract(tgz, []string{"a.js"}); err == nil || !strings.Contains(err.Error(), "exceeds") {
		t.Errorf("oversize: got %v", err)
	}
}

func TestNPMTarballURL(t *testing.T) {
	ok := []string{"https://registry.npmjs.org/redoc/-/redoc-2.5.4.tgz"}
	bad := []string{
		"http://registry.npmjs.org/redoc/-/redoc-2.5.4.tgz",
		"https://evil.example/redoc.tgz",
		"https://registry.npmjs.org.evil.example/x.tgz",
		"https://registry.npmjs.org:8443/x.tgz",
		"file:///etc/passwd",
	}
	for _, s := range ok {
		u, _ := url.Parse(s)
		if err := npmTarballURL(u); err != nil {
			t.Errorf("%s rejected: %v", s, err)
		}
	}
	for _, s := range bad {
		u, _ := url.Parse(s)
		if err := npmTarballURL(u); err == nil {
			t.Errorf("%s accepted", s)
		}
	}
}

func TestFetchMetaErrors(t *testing.T) {
	cases := map[string]string{
		"bad json":      `{`,
		"wrong version": `{"version":"9.9.9","dist":{"integrity":"sha512-x","tarball":"https://registry.npmjs.org/x.tgz"}}`,
		"no integrity":  `{"version":"1.0.0","dist":{"tarball":"https://registry.npmjs.org/x.tgz"}}`,
		"http tarball":  `{"version":"1.0.0","dist":{"integrity":"sha512-x","tarball":"http://registry.npmjs.org/x.tgz"}}`,
		"foreign host":  `{"version":"1.0.0","dist":{"integrity":"sha512-x","tarball":"https://evil.example/x.tgz"}}`,
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, _ *http.Request) {
				io.WriteString(rw, body)
			}))
			defer srv.Close()
			cfg := config{registry: srv.URL, client: srv.Client(), tarballOK: npmTarballURL}
			if _, _, err := fetchMeta(context.Background(), cfg, "redoc", "1.0.0"); err == nil {
				t.Error("want error")
			}
		})
	}
	notFound := httptest.NewServer(http.NotFoundHandler())
	defer notFound.Close()
	cfg := config{registry: notFound.URL, client: notFound.Client(), tarballOK: npmTarballURL}
	if _, _, err := fetchMeta(context.Background(), cfg, "redoc", "1.0.0"); err == nil {
		t.Error("404 must be an error")
	}
}

func TestRunRejectsNonExactVersion(t *testing.T) {
	w := newFakeWorld(t, false)
	w.write(t, "package.json", `{"devDependencies":{"@scalar/api-reference":"^1.0.0"}}`)
	cfg, _ := w.cfg(true)
	if err := run(context.Background(), cfg); err == nil || !strings.Contains(err.Error(), "exact version") {
		t.Errorf("got %v", err)
	}
}

func TestWriteFileAtomic(t *testing.T) {
	dir := t.TempDir()
	f := filepath.Join(dir, "sub", "a.txt")
	if err := writeFileAtomic(f, []byte("one")); err != nil {
		t.Fatal(err)
	}
	if err := writeFileAtomic(f, []byte("two")); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(f); string(b) != "two" {
		t.Errorf("got %q", b)
	}
	if m, _ := filepath.Glob(filepath.Join(dir, "sub", ".sync-ui-bundles-*")); len(m) != 0 {
		t.Errorf("temp files left behind: %v", m)
	}
}

func TestCheckLayout(t *testing.T) {
	g := layoutGuard{dir: "bundles", known: []string{"redoc.js", "redoc.standalone.js", "redoc.standalone.min.js", "redoc.standalone.module.js"}}
	ok := makeTarball(t, map[string]string{
		"package/bundles/redoc.js":                   "a",
		"package/bundles/redoc.standalone.js":        "b",
		"package/bundles/redoc.standalone.min.js":    "b",
		"package/bundles/redoc.standalone.module.js": "c",
		"package/bundles/redoc.d.ts":                 "types",
		"package/bundles/redoc.js.map":               "map",
		"package/other/chunk.js":                     "outside the guarded dir",
	})
	if err := checkLayout(ok, g, "redoc"); err != nil {
		t.Fatalf("known layout rejected: %v", err)
	}
	for _, extra := range []string{"bundles/chunk-abc.js", "bundles/redoc.css", "bundles/fonts/x.woff2", "bundles/worker.mjs"} {
		bad := makeTarball(t, map[string]string{
			"package/bundles/redoc.standalone.js": "b",
			"package/" + extra:                    "x",
		})
		if err := checkLayout(bad, g, "redoc"); err == nil || !strings.Contains(err.Error(), extra) || !strings.Contains(err.Error(), "ui/redocemb embedded assets") || strings.Contains(err.Error(), "ui/bundles") {
			t.Errorf("new loadable file %s: err = %v, want a layout error naming it", extra, err)
		}
	}
}

func TestRedocBundleIsGuarded(t *testing.T) {
	for _, b := range bundles {
		if b.pkg == "redoc" {
			if b.guard == nil || len(b.files) != 1 || b.files[0].src != "bundles/redoc.standalone.module.js" {
				t.Errorf("redoc bundle = %+v, want the single standalone ES module behind a layout guard", b)
			}
			return
		}
	}
	t.Error("no redoc bundle")
}
