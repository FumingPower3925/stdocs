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
}

type asset struct{ src, dst string }

var bundles = []bundle{
	{"@scalar/api-reference", "scalar", []asset{{"dist/browser/standalone.js", "standalone.js"}}},
	{"@stoplight/elements", "stoplight", []asset{
		{"web-components.min.js", "web-components.min.js"},
		{"styles.min.css", "styles.min.css"},
	}},
	{"redoc", "redoc", []asset{{"bundles/redoc.standalone.js", "redoc.standalone.js"}}},
	{"swagger-ui-dist", "swaggerui", []asset{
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
	if err := run(cfg); err != nil {
		fmt.Fprintln(os.Stderr, "sync-ui-bundles:", err)
		os.Exit(1)
	}
}

// change is one pending file write.
type change struct {
	path string
	data []byte
}

func run(cfg config) error {
	manifest, err := os.ReadFile(filepath.Join(cfg.root, "package.json"))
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
		cs, err := plan(cfg, b, v)
		if err != nil {
			return fmt.Errorf("%s@%s: %w", b.pkg, v, err)
		}
		fmt.Fprintf(cfg.out, "%s@%s: verified (%d file(s) to update)\n", b.pkg, v, len(cs))
		changes = append(changes, cs...)
	}
	for _, c := range changes {
		rel, _ := filepath.Rel(cfg.root, c.path)
		if cfg.check {
			fmt.Fprintf(cfg.out, "out of sync: %s\n", filepath.ToSlash(rel))
			continue
		}
		if err := os.WriteFile(c.path, c.data, 0o644); err != nil {
			return err
		}
		fmt.Fprintf(cfg.out, "updated: %s\n", filepath.ToSlash(rel))
	}
	if cfg.check && len(changes) > 0 {
		return fmt.Errorf("%d file(s) out of sync with package.json; run without -check", len(changes))
	}
	return nil
}

// plan downloads and verifies one bundle and returns the writes needed
// to bring the repository to version v. It touches no file.
func plan(cfg config, b bundle, v string) ([]change, error) {
	integrity, tarURL, err := fetchMeta(cfg, b.pkg, v)
	if err != nil {
		return nil, err
	}
	tgz, err := get(cfg.client, tarURL)
	if err != nil {
		return nil, err
	}
	if err := verifyIntegrity(tgz, integrity); err != nil {
		return nil, err
	}
	want := make([]string, len(b.files))
	for i, a := range b.files {
		want[i] = a.src
	}
	extracted, err := extract(tgz, want)
	if err != nil {
		return nil, err
	}

	embDir := filepath.Join(cfg.root, "ui", b.dir+"emb")
	var changes []change
	hashMap := map[string]string{} // old SRI -> new SRI
	var newHashes []string
	for _, a := range b.files {
		data := extracted[a.src]
		cdnURL := fmt.Sprintf("%s/npm/%s@%s/%s", strings.TrimRight(cfg.cdn, "/"), b.pkg, v, a.src)
		cdn, err := get(cfg.client, cdnURL)
		if err != nil {
			return nil, err
		}
		if !bytes.Equal(cdn, data) {
			return nil, fmt.Errorf("%s: jsDelivr bytes differ from the npm tarball", a.src)
		}
		newSRI := sri384(data)
		newHashes = append(newHashes, newSRI)
		target := filepath.Join(embDir, "assets", a.dst)
		old, err := os.ReadFile(target)
		switch {
		case err == nil:
			hashMap[sri384(old)] = newSRI
			if !bytes.Equal(old, data) {
				changes = append(changes, change{target, data})
			}
		case errors.Is(err, os.ErrNotExist):
			changes = append(changes, change{target, data})
		default:
			return nil, err
		}
	}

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
	pins := map[string]bool{}
	for _, f := range goFiles {
		src, err := os.ReadFile(f)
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

// extract reads the named files (relative to the tarball's "package/"
// root) out of a gzip tarball. Nothing is written to disk.
func extract(tgz []byte, names []string) (map[string][]byte, error) {
	zr, err := gzip.NewReader(bytes.NewReader(tgz))
	if err != nil {
		return nil, err
	}
	need := map[string]bool{}
	for _, n := range names {
		need[n] = true
	}
	got := map[string][]byte{}
	tr := tar.NewReader(zr)
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, err
		}
		name, ok := strings.CutPrefix(path.Clean(h.Name), "package/")
		if !ok || !need[name] || h.Typeflag != tar.TypeReg {
			continue
		}
		data, err := io.ReadAll(io.LimitReader(tr, maxDownload+1))
		if err != nil {
			return nil, err
		}
		if len(data) > maxDownload {
			return nil, fmt.Errorf("%s exceeds %d bytes", name, maxDownload)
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

var versionConst = regexp.MustCompile(`(?m)^const \w*[vV]ersion = "([^"]+)"`)

// currentVersion reads the pinned version constant of a ui package.
func currentVersion(file string) (string, error) {
	src, err := os.ReadFile(file)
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
func fetchMeta(cfg config, pkg, version string) (integrity, tarball string, err error) {
	u := fmt.Sprintf("%s/%s/%s", strings.TrimRight(cfg.registry, "/"), url.PathEscape(pkg), url.PathEscape(version))
	body, err := get(cfg.client, u)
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
	if err := json.Unmarshal(body, &m); err != nil {
		return "", "", fmt.Errorf("registry metadata: %w", err)
	}
	if m.Version != version {
		return "", "", fmt.Errorf("registry returned version %q", m.Version)
	}
	if m.Dist.Integrity == "" || m.Dist.Tarball == "" {
		return "", "", errors.New("registry metadata lacks dist.integrity or dist.tarball")
	}
	return m.Dist.Integrity, m.Dist.Tarball, nil
}

func get(c *http.Client, u string) ([]byte, error) {
	resp, err := c.Get(u)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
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
