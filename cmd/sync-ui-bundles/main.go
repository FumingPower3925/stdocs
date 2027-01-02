// Command sync-ui-bundles keeps the pinned docs UI bundles in step with
// the repo-root package.json.
//
// For each of @scalar/api-reference, @stoplight/elements, redoc and
// swagger-ui-dist it reads the version from package.json, fetches the
// package metadata from the npm registry, downloads the release tarball
// (it never runs npm or any lifecycle script), verifies the tarball
// against the registry's sha512 integrity value, extracts the exact
// bundle files, and checks that jsDelivr serves the same bytes. It then
// recomputes the sha384 SRI hashes and rewrites the version constants
// and hash pins in ui/<name>/*.go and ui/<name>emb/*.go together with
// the vendored files under ui/<name>emb/assets.
//
// Usage, from the repository root:
//
//	go run ./cmd/sync-ui-bundles          # update pins and assets
//	go run ./cmd/sync-ui-bundles -check   # verify only, change nothing
//
// -check (alias -dry-run) exits non-zero and lists every file that would
// change, so it doubles as a parity check for CI or a maintainer. The
// tool uses only the standard library; nothing is written until every
// bundle has been downloaded and verified.
package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha512"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

// maxDownload caps every HTTP body and every extracted tar entry.
const maxDownload = 64 << 20

// bundle describes one docs UI: the npm package, the files to take
// from its tarball, and where they are vendored.
type bundle struct {
	// pkg is the npm package name.
	pkg string
	// dir is the UI name: Go packages live in ui/<dir> and ui/<dir>emb.
	dir string
	// files maps a path inside the tarball (without the "package/"
	// prefix) to the file name under ui/<dir>emb/assets.
	files []asset
	// guard, when set, makes the tool fail loudly if a release ships
	// loadable files this tool does not know about (see layoutGuard).
	guard *layoutGuard
}

// layoutGuard pins the loadable-file layout of a tarball directory.
// Redoc 3's standalone ES module is one self-contained file; if a
// future release splits it into chunks or adds fonts or stylesheets, the
// vendored copy and the CSP would silently be incomplete. So every
// script, stylesheet, font or wasm file under dir must be in known, and a
// new one is an error telling the maintainer to teach the tool (and
// ui/<dir>emb) about it.
type layoutGuard struct {
	dir   string
	known []string
}

type asset struct{ src, dst string }

var bundles = []bundle{
	{pkg: "@scalar/api-reference", dir: "scalar", files: []asset{{"dist/browser/standalone.js", "standalone.js"}}},
	{pkg: "@stoplight/elements", dir: "stoplight", files: []asset{
		{"web-components.min.js", "web-components.min.js"},
		{"styles.min.css", "styles.min.css"},
	}},
	{pkg: "redoc", dir: "redoc", files: []asset{{"bundles/redoc.standalone.module.js", "redoc.standalone.js"}},
		// Since 3.5.0, redoc.standalone.js (and its twin redoc.standalone.min.js)
		// is a classic IIFE that sets a Redoc global; the ES module the docs
		// page imports is redoc.standalone.module.js, vendored under the
		// historical asset name redoc.standalone.js. redoc.js is the npm
		// library entry (needs a bundler), never loaded by the docs page.
		guard: &layoutGuard{dir: "bundles", known: []string{
			"redoc.js", "redoc.standalone.js", "redoc.standalone.min.js", "redoc.standalone.module.js",
		}}},
	{pkg: "swagger-ui-dist", dir: "swaggerui", files: []asset{
		{"swagger-ui-bundle.js", "swagger-ui-bundle.js"},
		{"swagger-ui.css", "swagger-ui.css"},
	}},
}

type config struct {
	root     string
	registry string
	cdn      string
	check    bool
	client   *http.Client
	out      io.Writer
	// tarballOK vets the dist.tarball URL the registry returns before
	// it is fetched. Production uses npmTarballURL; tests that serve
	// tarballs from a local server substitute their own.
	tarballOK func(*url.URL) error
}

func main() {
	var cfg config
	flag.StringVar(&cfg.root, "root", ".", "repository root")
	flag.StringVar(&cfg.registry, "registry", "https://registry.npmjs.org", "npm registry base URL")
	flag.StringVar(&cfg.cdn, "cdn", "https://cdn.jsdelivr.net", "jsDelivr base URL")
	flag.BoolVar(&cfg.check, "check", false, "verify only; exit 1 if any file would change")
	flag.BoolVar(&cfg.check, "dry-run", false, "alias for -check")
	flag.Parse()
	cfg.client = &http.Client{Timeout: 2 * time.Minute}
	cfg.out = os.Stdout
	cfg.tarballOK = npmTarballURL
	if err := run(context.Background(), cfg); err != nil {
		fmt.Fprintln(os.Stderr, "sync-ui-bundles:", err)
		os.Exit(1)
	}
}

// npmTarballURL accepts only https URLs on the public npm registry, so
// a hostile or compromised metadata response cannot redirect the
// download to another host or downgrade it to plain HTTP.
func npmTarballURL(u *url.URL) error {
	if u.Scheme != "https" || u.Hostname() != "registry.npmjs.org" || u.Port() != "" {
		return fmt.Errorf("refusing tarball URL %q: want an https URL on registry.npmjs.org", u.Redacted())
	}
	return nil
}

// change is one pending file write.
type change struct {
	path string
	data []byte
}

// say writes a progress line. A failed write to the progress stream
// must not abort a sync, so the error is dropped on purpose.
func say(cfg config, format string, args ...any) {
	_, _ = fmt.Fprintf(cfg.out, format, args...)
}

func run(ctx context.Context, cfg config) error {
	manifest, err := readFile(filepath.Join(cfg.root, "package.json"))
	if err != nil {
		return err
	}
	versions, err := parseManifest(manifest)
	if err != nil {
		return err
	}
	var changes []change
	for _, b := range bundles {
		v, ok := versions[b.pkg]
		if !ok {
			return fmt.Errorf("package.json has no devDependency %s", b.pkg)
		}
		if !versionRE.MatchString(v) {
			return fmt.Errorf("package.json pins %s to %q; want an exact version like 1.2.3", b.pkg, v)
		}
		cs, err := plan(ctx, cfg, b, v)
		if err != nil {
			return fmt.Errorf("%s@%s: %w", b.pkg, v, err)
		}
		say(cfg, "%s@%s: verified (%d file(s) to update)\n", b.pkg, v, len(cs))
		changes = append(changes, cs...)
	}
	for _, c := range changes {
		name := c.path
		if rel, err := filepath.Rel(cfg.root, c.path); err == nil {
			name = rel
		}
		name = filepath.ToSlash(name)
		if cfg.check {
			say(cfg, "out of sync: %s\n", name)
			continue
		}
		if err := writeFileAtomic(c.path, c.data); err != nil {
			return err
		}
		say(cfg, "updated: %s\n", name)
	}
	if cfg.check && len(changes) > 0 {
		return fmt.Errorf("%d file(s) out of sync with package.json; run without -check", len(changes))
	}
	return nil
}

// versionRE matches an exact semver version; ranges, tags and build
// metadata are rejected so the value is safe inside a URL.
var versionRE = regexp.MustCompile(`^\d+\.\d+\.\d+(-[0-9A-Za-z][0-9A-Za-z.-]*)?$`)

// readFile reads a path derived from the -root flag. The tool is run
// by a maintainer on their own checkout, so the path is trusted.
func readFile(name string) ([]byte, error) {
	return os.ReadFile(name) //nolint:gosec // G304: maintainer-supplied repo path, not remote input
}

// writeFileAtomic replaces name with data through a temporary file in
// the same directory followed by a rename, so an interrupted run never
// leaves a half-written bundle. An existing file keeps its mode.
func writeFileAtomic(name string, data []byte) (err error) {
	mode := os.FileMode(0o644)
	if fi, statErr := os.Stat(name); statErr == nil {
		mode = fi.Mode().Perm()
	}
	if err = os.MkdirAll(filepath.Dir(name), 0o750); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(name), ".sync-ui-bundles-*")
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = os.Remove(tmp.Name())
		}
	}()
	if _, err = tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err = tmp.Close(); err != nil {
		return err
	}
	if err = os.Chmod(tmp.Name(), mode); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), name)
}

// plan downloads and verifies one bundle and returns the writes needed
// to bring the repository to version v. It touches no file.
func plan(ctx context.Context, cfg config, b bundle, v string) ([]change, error) {
	extracted, err := download(ctx, cfg, b, v)
	if err != nil {
		return nil, err
	}
	assets, hashMap, newHashes, err := planAssets(ctx, cfg, b, v, extracted)
	if err != nil {
		return nil, err
	}
	goChanges, err := planGoFiles(cfg, b, v, hashMap, newHashes)
	if err != nil {
		return nil, err
	}
	return append(assets, goChanges...), nil
}

// download fetches the release tarball, verifies it against the
// registry's integrity value and extracts the bundle files.
func download(ctx context.Context, cfg config, b bundle, v string) (map[string][]byte, error) {
	integrity, tarURL, err := fetchMeta(ctx, cfg, b.pkg, v)
	if err != nil {
		return nil, err
	}
	tgz, err := get(ctx, cfg.client, tarURL)
	if err != nil {
		return nil, err
	}
	if err = verifyIntegrity(tgz, integrity); err != nil {
		return nil, err
	}
	if b.guard != nil {
		if err = checkLayout(tgz, *b.guard, b.dir); err != nil {
			return nil, err
		}
	}
	want := make([]string, len(b.files))
	for i, a := range b.files {
		want[i] = a.src
	}
	return extract(tgz, want)
}

// planAssets compares every extracted file with jsDelivr and with the
// vendored copy, returning the asset writes, the old-to-new SRI map
// and the new hashes.
func planAssets(ctx context.Context, cfg config, b bundle, v string, extracted map[string][]byte) (changes []change, hashMap map[string]string, newHashes []string, err error) {
	hashMap = map[string]string{}
	newHashes = make([]string, 0, len(b.files))
	embDir := filepath.Join(cfg.root, "ui", b.dir+"emb")
	for _, a := range b.files {
		data := extracted[a.src]
		cdnURL := fmt.Sprintf("%s/npm/%s@%s/%s", strings.TrimRight(cfg.cdn, "/"), b.pkg, v, a.src)
		cdn, getErr := get(ctx, cfg.client, cdnURL)
		if getErr != nil {
			return nil, nil, nil, getErr
		}
		if !bytes.Equal(cdn, data) {
			return nil, nil, nil, fmt.Errorf("%s: jsDelivr bytes differ from the npm tarball", a.src)
		}
		newSRI := sri384(data)
		newHashes = append(newHashes, newSRI)
		target := filepath.Join(embDir, "assets", a.dst)
		old, readErr := readFile(target)
		switch {
		case readErr == nil:
			hashMap[sri384(old)] = newSRI
			if !bytes.Equal(old, data) {
				changes = append(changes, change{target, data})
			}
		case errors.Is(readErr, os.ErrNotExist):
			changes = append(changes, change{target, data})
		default:
			return nil, nil, nil, readErr
		}
	}
	return changes, hashMap, newHashes, nil
}

// planGoFiles rewrites the version and hash pins in ui/<dir> and
// ui/<dir>emb and checks that every new hash ends up pinned.
func planGoFiles(cfg config, b bundle, v string, hashMap map[string]string, newHashes []string) ([]change, error) {
	var goFiles []string
	for _, d := range []string{b.dir, b.dir + "emb"} {
		m, err := filepath.Glob(filepath.Join(cfg.root, "ui", d, "*.go"))
		if err != nil {
			return nil, err
		}
		goFiles = append(goFiles, m...)
	}
	sort.Strings(goFiles)
	oldVer, err := currentVersion(filepath.Join(cfg.root, "ui", b.dir, b.dir+".go"))
	if err != nil {
		return nil, err
	}
	var changes []change
	pins := map[string]bool{}
	for _, f := range goFiles {
		src, err := readFile(f)
		if err != nil {
			return nil, err
		}
		out := rewrite(string(src), oldVer, v, hashMap)
		for _, h := range newHashes {
			if strings.Contains(out, h) {
				pins[h] = true
			}
		}
		if out != string(src) {
			changes = append(changes, change{f, []byte(out)})
		}
	}
	for _, h := range newHashes {
		if !pins[h] {
			return nil, fmt.Errorf("no ui/%s*/*.go pin carries %s after rewriting; the pin and the vendored bytes had drifted, fix by hand", b.dir, h)
		}
	}
	return changes, nil
}

// parseManifest returns the devDependencies of a package.json.
func parseManifest(data []byte) (map[string]string, error) {
	var m struct {
		DevDependencies map[string]string `json:"devDependencies"`
	}
	if err := json.Unmarshal(data, &m); err != nil {
		return nil, fmt.Errorf("parse package.json: %w", err)
	}
	return m.DevDependencies, nil
}

// sri384 returns the sha384 Subresource Integrity string of data.
func sri384(data []byte) string {
	sum := sha512.Sum384(data)
	return "sha384-" + base64.StdEncoding.EncodeToString(sum[:])
}

// verifyIntegrity checks data against an npm "sha512-<base64>" value.
func verifyIntegrity(data []byte, integrity string) error {
	b64, ok := strings.CutPrefix(integrity, "sha512-")
	if !ok {
		return fmt.Errorf("registry integrity %q is not sha512", integrity)
	}
	sum := sha512.Sum512(data)
	if got := base64.StdEncoding.EncodeToString(sum[:]); got != b64 {
		return fmt.Errorf("tarball sha512 mismatch: got sha512-%s, registry says %s", got, integrity)
	}
	return nil
}

// maxTarball caps the decompressed size of a tarball, so entries that
// are skipped cannot inflate without bound either.
const maxTarball = 256 << 20

// extract reads the named files (relative to the tarball's "package/"
// root) out of a gzip tarball. Nothing is written to disk. A wanted
// name that appears twice, is not a regular file or is oversized is an
// error.
func extract(tgz []byte, names []string) (map[string][]byte, error) {
	zr, err := gzip.NewReader(bytes.NewReader(tgz))
	if err != nil {
		return nil, err
	}
	defer func() { _ = zr.Close() }()
	need := map[string]bool{}
	for _, n := range names {
		need[n] = true
	}
	got := map[string][]byte{}
	tr := tar.NewReader(io.LimitReader(zr, maxTarball))
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, err
		}
		name, ok := strings.CutPrefix(path.Clean(h.Name), "package/")
		if !ok || !need[name] {
			continue
		}
		if h.Typeflag != tar.TypeReg {
			return nil, fmt.Errorf("package/%s is not a regular file", name)
		}
		if _, dup := got[name]; dup {
			return nil, fmt.Errorf("tarball has package/%s twice", name)
		}
		if h.Size > maxDownload {
			return nil, fmt.Errorf("package/%s exceeds %d bytes", name, maxDownload)
		}
		data, err := io.ReadAll(io.LimitReader(tr, maxDownload+1))
		if err != nil {
			return nil, err
		}
		if len(data) > maxDownload {
			return nil, fmt.Errorf("package/%s exceeds %d bytes", name, maxDownload)
		}
		got[name] = data
	}
	for _, n := range names {
		if _, ok := got[n]; !ok {
			return nil, fmt.Errorf("tarball has no package/%s", n)
		}
	}
	return got, nil
}

// loadableExt are the extensions of files a browser can load as part of
// a page: scripts, stylesheets, fonts and wasm.
var loadableExt = map[string]bool{
	".js": true, ".mjs": true, ".cjs": true, ".css": true,
	".woff": true, ".woff2": true, ".ttf": true, ".otf": true, ".wasm": true,
}

// checkLayout fails when the tarball has a loadable file under g.dir
// that is not in g.known (see layoutGuard); uiName names the ui/<uiName>emb
// package the error points at. Nothing is extracted.
func checkLayout(tgz []byte, g layoutGuard, uiName string) error {
	zr, err := gzip.NewReader(bytes.NewReader(tgz))
	if err != nil {
		return err
	}
	defer func() { _ = zr.Close() }()
	known := map[string]bool{}
	for _, k := range g.known {
		known[g.dir+"/"+k] = true
	}
	tr := tar.NewReader(io.LimitReader(zr, maxTarball))
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		name, ok := strings.CutPrefix(path.Clean(h.Name), "package/")
		if !ok || !strings.HasPrefix(name, g.dir+"/") || h.Typeflag == tar.TypeDir {
			continue
		}
		if loadableExt[strings.ToLower(path.Ext(name))] && !known[name] {
			return fmt.Errorf("package/%s is a loadable file this tool does not know about: the package layout changed (chunks, fonts or styles?); update cmd/sync-ui-bundles, the ui/%semb embedded assets and the CSP before bumping", name, uiName)
		}
	}
}

var versionConst = regexp.MustCompile(`(?m)^const \w*[vV]ersion = "([^"]+)"`)

// currentVersion reads the pinned version constant of a ui package.
func currentVersion(file string) (string, error) {
	src, err := readFile(file)
	if err != nil {
		return "", err
	}
	m := versionConst.FindSubmatch(src)
	if m == nil {
		return "", fmt.Errorf("%s: no version constant found", file)
	}
	return string(m[1]), nil
}

// rewrite replaces the whole-number version oldVer with newVer and every
// old SRI hash with its new one. A version is only matched when it is not
// part of a longer dotted number (so 2.5.4 never matches inside 12.5.40
// or 2.5.4.1).
func rewrite(src, oldVer, newVer string, hashes map[string]string) string {
	for o, n := range hashes {
		src = strings.ReplaceAll(src, o, n)
	}
	if oldVer == newVer {
		return src
	}
	var b strings.Builder
	for {
		i := strings.Index(src, oldVer)
		if i < 0 {
			b.WriteString(src)
			return b.String()
		}
		end := i + len(oldVer)
		if versionBoundary(src, i, end) {
			b.WriteString(src[:i])
			b.WriteString(newVer)
		} else {
			b.WriteString(src[:end])
		}
		src = src[end:]
	}
}

func versionBoundary(s string, start, end int) bool {
	isDigit := func(c byte) bool { return c >= '0' && c <= '9' }
	if start > 0 {
		c := s[start-1]
		if isDigit(c) || (c == '.' && start > 1 && isDigit(s[start-2])) {
			return false
		}
	}
	if end < len(s) {
		c := s[end]
		if isDigit(c) || (c == '.' && end+1 < len(s) && isDigit(s[end+1])) {
			return false
		}
	}
	return true
}

// fetchMeta returns the sha512 integrity and tarball URL of a release.
func fetchMeta(ctx context.Context, cfg config, pkg, version string) (integrity, tarball string, err error) {
	u := fmt.Sprintf("%s/%s/%s", strings.TrimRight(cfg.registry, "/"), url.PathEscape(pkg), url.PathEscape(version))
	body, err := get(ctx, cfg.client, u)
	if err != nil {
		return "", "", err
	}
	var m struct {
		Version string `json:"version"`
		Dist    struct {
			Integrity string `json:"integrity"`
			Tarball   string `json:"tarball"`
		} `json:"dist"`
	}
	if err = json.Unmarshal(body, &m); err != nil {
		return "", "", fmt.Errorf("registry metadata: %w", err)
	}
	if m.Version != version {
		return "", "", fmt.Errorf("registry returned version %q", m.Version)
	}
	if m.Dist.Integrity == "" || m.Dist.Tarball == "" {
		return "", "", errors.New("registry metadata lacks dist.integrity or dist.tarball")
	}
	tu, err := url.Parse(m.Dist.Tarball)
	if err != nil {
		return "", "", fmt.Errorf("registry tarball URL: %w", err)
	}
	if err = cfg.tarballOK(tu); err != nil {
		return "", "", err
	}
	return m.Dist.Integrity, m.Dist.Tarball, nil
}

func get(ctx context.Context, c *http.Client, u string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, http.NoBody)
	if err != nil {
		return nil, err
	}
	resp, err := c.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GET %s: %s", u, resp.Status)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxDownload+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxDownload {
		return nil, fmt.Errorf("GET %s: body exceeds %d bytes", u, maxDownload)
	}
	return data, nil
}
