package vite

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"html/template"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
)

const (
	// DefaultInertiaSSRURL is the default Inertia SSR endpoint returned by
	// InertiaSSRURL when Vite is not running in hot mode and no custom default is given.
	DefaultInertiaSSRURL = "http://127.0.0.1:13714/render"
)

var (
	// ErrManifestNotFound is returned when neither manifest.json nor
	// .vite/manifest.json can be found in the configured build directory.
	ErrManifestNotFound = errors.New("vite: manifest not found")
	// ErrAssetNotFound is returned when an entry point is missing from the Vite manifest.
	ErrAssetNotFound = errors.New("vite: asset not found in manifest")
	// ErrHotFileEmpty is returned when the Vite hot file exists but is empty.
	ErrHotFileEmpty = errors.New("vite: hot file is empty")
)

type chunk struct {
	File           string   `json:"file"`
	Name           string   `json:"name"`
	Src            string   `json:"src"`
	IsEntry        bool     `json:"isEntry"`
	IsDynamicEntry bool     `json:"isDynamicEntry"`
	Imports        []string `json:"imports"`
	DynamicImports []string `json:"dynamicImports"`
	CSS            []string `json:"css"`
	Assets         []string `json:"assets"`
}

// Vite resolves frontend assets from either a running Vite dev server (via the
// public hot file) or a production Vite manifest on disk or in an fs.FS.
type Vite struct {
	publicDir string
	buildDir  string
	fs        fs.FS

	mu           sync.RWMutex
	manifest     map[string]chunk
	manifestHash string
}

// New creates a Vite asset manager rooted at publicDir with compiled assets in
// buildDir. If an fs.FS is supplied (such as an embed.FS), hot-file checks and
// manifest reads use that filesystem instead of the OS disk.
func New(publicDir, buildDir string, files ...fs.FS) *Vite {
	var fsys fs.FS
	if len(files) > 0 && files[0] != nil {
		fsys = files[0]
	}

	return &Vite{
		publicDir: publicDir,
		buildDir:  buildDir,
		fs:        fsys,
	}
}

// IsRunningHot reports whether a non-empty Vite hot file exists in publicDir.
func (v *Vite) IsRunningHot() bool {
	_, err := v.HotURL()
	return err == nil
}

// HotURL reads and returns the trimmed Vite dev-server URL from the hot file.
func (v *Vite) HotURL() (string, error) {
	data, err := v.readFile(v.joinPath(v.publicDir, "hot"))
	if err != nil {
		return "", err
	}

	url := strings.TrimRight(strings.TrimSpace(string(data)), "/")
	if url == "" {
		return "", ErrHotFileEmpty
	}

	return url, nil
}

// Asset resolves the public URL for entry. When the Vite dev server is running
// hot, it returns the dev server URL; otherwise it reads the production manifest.
func (v *Vite) Asset(entry string) (string, error) {
	if hotURL, err := v.HotURL(); err == nil {
		return hotURL + "/" + strings.TrimPrefix(entry, "/"), nil
	}

	manifest, _, err := v.loadManifest()
	if err != nil {
		return "", err
	}

	ch, ok := manifest[entry]
	if !ok {
		return "", fmt.Errorf("%w: %s", ErrAssetNotFound, entry)
	}

	return v.assetURL(ch.File), nil
}

// CSS returns the deduplicated stylesheet URLs associated with entry and its
// transitive imports in production, or nil when running hot.
func (v *Vite) CSS(entry string) ([]string, error) {
	if v.IsRunningHot() {
		return nil, nil
	}

	manifest, _, err := v.loadManifest()
	if err != nil {
		return nil, err
	}

	return v.cssFromManifest(manifest, entry)
}

func (v *Vite) cssFromManifest(manifest map[string]chunk, entry string) ([]string, error) {
	if _, ok := manifest[entry]; !ok {
		return nil, fmt.Errorf("%w: %s", ErrAssetNotFound, entry)
	}

	var urls []string
	visited := make(map[string]bool)
	seenCSS := make(map[string]bool)

	var collect func(key string)
	collect = func(key string) {
		if visited[key] {
			return
		}
		visited[key] = true

		ch, ok := manifest[key]
		if !ok {
			return
		}

		for _, imp := range ch.Imports {
			collect(imp)
		}

		for _, cssFile := range ch.CSS {
			u := v.assetURL(cssFile)
			urls = appendUnique(urls, seenCSS, u)
		}
	}

	collect(entry)
	return urls, nil
}

// Preload returns the deduplicated modulepreload URLs for transitive imports of
// entry in production, or nil when running hot.
func (v *Vite) Preload(entry string) ([]string, error) {
	if v.IsRunningHot() {
		return nil, nil
	}

	manifest, _, err := v.loadManifest()
	if err != nil {
		return nil, err
	}

	return v.preloadFromManifest(manifest, entry)
}

func (v *Vite) preloadFromManifest(manifest map[string]chunk, entry string) ([]string, error) {
	ch, ok := manifest[entry]
	if !ok {
		return nil, fmt.Errorf("%w: %s", ErrAssetNotFound, entry)
	}

	var urls []string
	visited := map[string]bool{entry: true}
	seenFiles := make(map[string]bool)

	var collect func(imports []string)
	collect = func(imports []string) {
		for _, imp := range imports {
			if visited[imp] {
				continue
			}
			visited[imp] = true

			dep, exists := manifest[imp]
			if !exists {
				continue
			}

			collect(dep.Imports)

			u := v.assetURL(dep.File)
			urls = appendUnique(urls, seenFiles, u)
		}
	}

	collect(ch.Imports)
	return urls, nil
}

// ManifestHash returns the SHA-256 hex digest of the production manifest file,
// or an empty string when running hot.
func (v *Vite) ManifestHash() (string, error) {
	if v.IsRunningHot() {
		return "", nil
	}

	_, hash, err := v.loadManifest()
	if err != nil {
		return "", err
	}

	return hash, nil
}

// InertiaSSRURL returns the Vite dev server's /__inertia_ssr endpoint when
// running hot, defaultURL if non-empty, or DefaultInertiaSSRURL otherwise.
func (v *Vite) InertiaSSRURL(defaultURL string) (string, error) {
	if hotURL, err := v.HotURL(); err == nil {
		return hotURL + "/__inertia_ssr", nil
	}

	if defaultURL != "" {
		return defaultURL, nil
	}

	return DefaultInertiaSSRURL, nil
}

// Tags renders HTML <script> and <link> tags for entries. In hot mode it
// includes the @vite/client script; in production it includes deduplicated
// stylesheets, modulepreload links, and module scripts.
func (v *Vite) Tags(entries ...string) (template.HTML, error) {
	if hotURL, err := v.HotURL(); err == nil {
		var b strings.Builder
		writeModuleScript(&b, hotURL+"/@vite/client")
		for _, entry := range entries {
			u := hotURL + "/" + strings.TrimPrefix(entry, "/")
			if isCSSPath(entry) {
				writeStylesheet(&b, u)
			} else {
				writeModuleScript(&b, u)
			}
		}
		return template.HTML(b.String()), nil
	}

	manifest, _, err := v.loadManifest()
	if err != nil {
		return "", err
	}

	var styles, preloads, scripts []string
	seenStyle := make(map[string]bool)
	seenPreload := make(map[string]bool)
	seenScript := make(map[string]bool)

	for _, entry := range entries {
		ch, ok := manifest[entry]
		if !ok {
			return "", fmt.Errorf("%w: %s", ErrAssetNotFound, entry)
		}

		assetURL := v.assetURL(ch.File)
		if isCSSPath(entry) {
			styles = appendUnique(styles, seenStyle, assetURL)
			continue
		}

		cssURLs, _ := v.cssFromManifest(manifest, entry)
		for _, u := range cssURLs {
			styles = appendUnique(styles, seenStyle, u)
		}

		preloadURLs, _ := v.preloadFromManifest(manifest, entry)
		for _, u := range preloadURLs {
			preloads = appendUnique(preloads, seenPreload, u)
		}

		scripts = appendUnique(scripts, seenScript, assetURL)
	}

	var b strings.Builder
	for _, u := range styles {
		writeStylesheet(&b, u)
	}
	for _, u := range preloads {
		writeModulePreload(&b, u)
	}
	for _, u := range scripts {
		writeModuleScript(&b, u)
	}

	return template.HTML(b.String()), nil
}

// ReactRefresh returns the Vite React Refresh preamble script when running hot,
// or an empty string in production.
func (v *Vite) ReactRefresh() (template.HTML, error) {
	hotURL, err := v.HotURL()
	if err != nil {
		return "", nil
	}

	escaped := template.JSEscapeString(hotURL + "/@react-refresh")
	return template.HTML(fmt.Sprintf(`<script type="module">
import RefreshRuntime from '%s'
RefreshRuntime.injectIntoGlobalHook(window)
window.$RefreshReg$ = () => {}
window.$RefreshSig$ = () => (type) => type
window.__vite_plugin_react_preamble_installed__ = true
</script>`, escaped)), nil
}

func (v *Vite) loadManifest() (map[string]chunk, string, error) {
	v.mu.RLock()
	if v.manifest != nil {
		m, h := v.manifest, v.manifestHash
		v.mu.RUnlock()
		return m, h, nil
	}
	v.mu.RUnlock()

	v.mu.Lock()
	defer v.mu.Unlock()

	if v.manifest != nil {
		return v.manifest, v.manifestHash, nil
	}

	data, err := v.readManifestBytes()
	if err != nil {
		return nil, "", err
	}

	var parsed map[string]chunk
	if err := json.Unmarshal(data, &parsed); err != nil {
		return nil, "", fmt.Errorf("vite: invalid manifest: %w", err)
	}

	sum := sha256.Sum256(data)
	hash := hex.EncodeToString(sum[:])

	v.manifest = parsed
	v.manifestHash = hash
	return parsed, hash, nil
}

func (v *Vite) readManifestBytes() ([]byte, error) {
	candidates := []string{
		v.joinPath(v.publicDir, v.buildDir, "manifest.json"),
		v.joinPath(v.publicDir, v.buildDir, ".vite", "manifest.json"),
	}

	for _, candidate := range candidates {
		data, err := v.readFile(candidate)
		if err == nil {
			return data, nil
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return nil, err
		}
	}

	return nil, ErrManifestNotFound
}

func (v *Vite) readFile(name string) ([]byte, error) {
	if v.fs != nil {
		return fs.ReadFile(v.fs, name)
	}
	return os.ReadFile(name)
}

func (v *Vite) joinPath(parts ...string) string {
	var cleaned []string
	if v.fs != nil {
		for _, p := range parts {
			trimmed := strings.Trim(p, "/")
			if trimmed != "" && trimmed != "." {
				cleaned = append(cleaned, trimmed)
			}
		}
		return path.Join(cleaned...)
	}

	for _, p := range parts {
		if p != "" && p != "." {
			cleaned = append(cleaned, p)
		}
	}
	return filepath.Join(cleaned...)
}

func (v *Vite) assetURL(file string) string {
	cleanBuild := strings.Trim(v.buildDir, "/")
	cleanFile := strings.TrimPrefix(file, "/")
	if cleanBuild == "" || cleanBuild == "." {
		return "/" + cleanFile
	}
	return "/" + cleanBuild + "/" + cleanFile
}

func isCSSPath(entry string) bool {
	switch strings.ToLower(path.Ext(entry)) {
	case ".css", ".scss", ".sass", ".less", ".styl", ".stylus", ".pcss", ".postcss":
		return true
	default:
		return false
	}
}

func appendUnique(dst []string, seen map[string]bool, val string) []string {
	if seen[val] {
		return dst
	}
	seen[val] = true
	return append(dst, val)
}

func writeStylesheet(b *strings.Builder, href string) {
	b.WriteString(`<link rel="stylesheet" href="`)
	b.WriteString(html.EscapeString(href))
	b.WriteString(`">`)
}

func writeModulePreload(b *strings.Builder, href string) {
	b.WriteString(`<link rel="modulepreload" href="`)
	b.WriteString(html.EscapeString(href))
	b.WriteString(`">`)
}

func writeModuleScript(b *strings.Builder, src string) {
	b.WriteString(`<script type="module" src="`)
	b.WriteString(html.EscapeString(src))
	b.WriteString(`"></script>`)
}
