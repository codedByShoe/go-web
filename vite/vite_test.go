package vite

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"html/template"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"testing/fstest"
)

const sampleManifest = `{
  "resources/css/app.css": {
    "file": "assets/app-css.css",
    "src": "resources/css/app.css",
    "isEntry": true
  },
  "resources/js/app.js": {
    "file": "assets/app-main.js",
    "name": "app",
    "src": "resources/js/app.js",
    "isEntry": true,
    "imports": ["_vendor.js", "_shared.js", "_missing.js"],
    "css": ["assets/app.css", "assets/shared.css"]
  },
  "_vendor.js": {
    "file": "assets/vendor.js",
    "imports": ["_shared.js"],
    "css": ["assets/vendor.css"]
  },
  "_shared.js": {
    "file": "assets/shared.js",
    "imports": ["_vendor.js"],
    "css": ["assets/shared.css"]
  }
}`

func TestViteHotModeDiskAndFS(t *testing.T) {
	t.Run("DiskHotMode", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "hot"), []byte("  http://localhost:5173/ \n"), 0o600); err != nil {
			t.Fatal(err)
		}

		v := New(dir, "build")
		if !v.IsRunningHot() {
			t.Fatal("expected IsRunningHot to be true")
		}

		hotURL, err := v.HotURL()
		if err != nil || hotURL != "http://localhost:5173" {
			t.Fatalf("unexpected HotURL: %q err=%v", hotURL, err)
		}

		asset, err := v.Asset("/resources/js/app.js")
		if err != nil || asset != "http://localhost:5173/resources/js/app.js" {
			t.Fatalf("unexpected Asset in hot mode: %q err=%v", asset, err)
		}

		css, err := v.CSS("resources/js/app.js")
		if err != nil || css != nil {
			t.Fatalf("expected nil CSS in hot mode, got %v err=%v", css, err)
		}

		preload, err := v.Preload("resources/js/app.js")
		if err != nil || preload != nil {
			t.Fatalf("expected nil Preload in hot mode, got %v err=%v", preload, err)
		}

		hash, err := v.ManifestHash()
		if err != nil || hash != "" {
			t.Fatalf("expected empty ManifestHash in hot mode, got %q err=%v", hash, err)
		}

		ssrURL, err := v.InertiaSSRURL("http://custom:13714/render")
		if err != nil || ssrURL != "http://localhost:5173/__inertia_ssr" {
			t.Fatalf("unexpected InertiaSSRURL: %q err=%v", ssrURL, err)
		}

		tags, err := v.Tags("resources/css/app.css", "resources/js/app.js")
		if err != nil {
			t.Fatalf("unexpected Tags error: %v", err)
		}
		wantTags := template.HTML(
			`<script type="module" src="http://localhost:5173/@vite/client"></script>` +
				`<link rel="stylesheet" href="http://localhost:5173/resources/css/app.css">` +
				`<script type="module" src="http://localhost:5173/resources/js/app.js"></script>`,
		)
		if tags != wantTags {
			t.Fatalf("unexpected hot Tags:\ngot:  %s\nwant: %s", tags, wantTags)
		}

		rr, err := v.ReactRefresh()
		if err != nil {
			t.Fatalf("unexpected ReactRefresh error: %v", err)
		}
		wantRR := template.HTML(`<script type="module">
import RefreshRuntime from 'http://localhost:5173/@react-refresh'
RefreshRuntime.injectIntoGlobalHook(window)
window.$RefreshReg$ = () => {}
window.$RefreshSig$ = () => (type) => type
window.__vite_plugin_react_preamble_installed__ = true
</script>`)
		if rr != wantRR {
			t.Fatalf("unexpected ReactRefresh:\ngot:  %s\nwant: %s", rr, wantRR)
		}
	})

	t.Run("EmptyAndMissingHotFile", func(t *testing.T) {
		fsys := fstest.MapFS{
			"public/hot": &fstest.MapFile{Data: []byte("   \n")},
		}

		v := New("public", "build", fsys)
		if v.IsRunningHot() {
			t.Fatal("expected empty hot file to report false")
		}
		if _, err := v.HotURL(); !errors.Is(err, ErrHotFileEmpty) {
			t.Fatalf("expected ErrHotFileEmpty, got %v", err)
		}

		vMissing := New("", "build", fstest.MapFS{})
		if vMissing.IsRunningHot() {
			t.Fatal("expected missing hot file to report false")
		}
		if _, err := vMissing.HotURL(); err == nil {
			t.Fatal("expected error for missing hot file")
		}
	})
}

func TestViteProductionManifestAndCaching(t *testing.T) {
	t.Run("Vite4ManifestOnFS", func(t *testing.T) {
		fsys := fstest.MapFS{
			"public/build/manifest.json": &fstest.MapFile{Data: []byte(sampleManifest)},
		}

		v := New("public", "build", fsys)
		if v.IsRunningHot() {
			t.Fatal("expected IsRunningHot to be false")
		}

		asset, err := v.Asset("resources/js/app.js")
		if err != nil || asset != "/build/assets/app-main.js" {
			t.Fatalf("unexpected Asset: %q err=%v", asset, err)
		}

		css, err := v.CSS("resources/js/app.js")
		if err != nil {
			t.Fatalf("unexpected CSS error: %v", err)
		}
		wantCSS := []string{
			"/build/assets/shared.css",
			"/build/assets/vendor.css",
			"/build/assets/app.css",
		}
		if !slices.Equal(css, wantCSS) {
			t.Fatalf("unexpected CSS: got %v want %v", css, wantCSS)
		}

		preload, err := v.Preload("resources/js/app.js")
		if err != nil {
			t.Fatalf("unexpected Preload error: %v", err)
		}
		wantPreload := []string{
			"/build/assets/shared.js",
			"/build/assets/vendor.js",
		}
		if !slices.Equal(preload, wantPreload) {
			t.Fatalf("unexpected Preload: got %v want %v", preload, wantPreload)
		}

		sum := sha256.Sum256([]byte(sampleManifest))
		wantHash := hex.EncodeToString(sum[:])
		hash, err := v.ManifestHash()
		if err != nil || hash != wantHash {
			t.Fatalf("unexpected ManifestHash: got %q want %q err=%v", hash, wantHash, err)
		}

		ssrDefault, err := v.InertiaSSRURL("")
		if err != nil || ssrDefault != DefaultInertiaSSRURL {
			t.Fatalf("unexpected default SSR URL: %q err=%v", ssrDefault, err)
		}
		ssrCustom, err := v.InertiaSSRURL("http://ssr:13714/render")
		if err != nil || ssrCustom != "http://ssr:13714/render" {
			t.Fatalf("unexpected custom SSR URL: %q err=%v", ssrCustom, err)
		}

		tags, err := v.Tags("resources/css/app.css", "resources/js/app.js", "resources/js/app.js")
		if err != nil {
			t.Fatalf("unexpected Tags error: %v", err)
		}
		wantTags := template.HTML(
			`<link rel="stylesheet" href="/build/assets/app-css.css">` +
				`<link rel="stylesheet" href="/build/assets/shared.css">` +
				`<link rel="stylesheet" href="/build/assets/vendor.css">` +
				`<link rel="stylesheet" href="/build/assets/app.css">` +
				`<link rel="modulepreload" href="/build/assets/shared.js">` +
				`<link rel="modulepreload" href="/build/assets/vendor.js">` +
				`<script type="module" src="/build/assets/app-main.js"></script>`,
		)
		if tags != wantTags {
			t.Fatalf("unexpected production Tags:\ngot:  %s\nwant: %s", tags, wantTags)
		}

		rr, err := v.ReactRefresh()
		if err != nil || rr != "" {
			t.Fatalf("expected empty ReactRefresh in production, got %q err=%v", rr, err)
		}
	})

	t.Run("Vite5DotViteManifestOnDiskAndEmptyBuildDir", func(t *testing.T) {
		dir := t.TempDir()
		viteDir := filepath.Join(dir, ".vite")
		if err := os.MkdirAll(viteDir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(viteDir, "manifest.json"), []byte(sampleManifest), 0o600); err != nil {
			t.Fatal(err)
		}

		v := New(dir, "")
		asset, err := v.Asset("resources/js/app.js")
		if err != nil || asset != "/assets/app-main.js" {
			t.Fatalf("unexpected Asset with empty buildDir: %q err=%v", asset, err)
		}
	})

	t.Run("ConcurrentReads", func(t *testing.T) {
		fsys := fstest.MapFS{
			"build/.vite/manifest.json": &fstest.MapFile{Data: []byte(sampleManifest)},
		}
		v := New("", "build", fsys)

		var wg sync.WaitGroup
		for range 16 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				if _, err := v.Asset("resources/js/app.js"); err != nil {
					t.Error(err)
				}
				if _, err := v.CSS("resources/js/app.js"); err != nil {
					t.Error(err)
				}
				if _, err := v.Preload("resources/js/app.js"); err != nil {
					t.Error(err)
				}
				if _, err := v.ManifestHash(); err != nil {
					t.Error(err)
				}
			}()
		}
		wg.Wait()
	})
}

func TestViteErrors(t *testing.T) {
	t.Run("ManifestNotFound", func(t *testing.T) {
		v := New("public", "build", fstest.MapFS{})
		if _, err := v.Asset("app.js"); !errors.Is(err, ErrManifestNotFound) {
			t.Fatalf("expected ErrManifestNotFound from Asset, got %v", err)
		}
		if _, err := v.CSS("app.js"); !errors.Is(err, ErrManifestNotFound) {
			t.Fatalf("expected ErrManifestNotFound from CSS, got %v", err)
		}
		if _, err := v.Preload("app.js"); !errors.Is(err, ErrManifestNotFound) {
			t.Fatalf("expected ErrManifestNotFound from Preload, got %v", err)
		}
		if _, err := v.ManifestHash(); !errors.Is(err, ErrManifestNotFound) {
			t.Fatalf("expected ErrManifestNotFound from ManifestHash, got %v", err)
		}
		if _, err := v.Tags("app.js"); !errors.Is(err, ErrManifestNotFound) {
			t.Fatalf("expected ErrManifestNotFound from Tags, got %v", err)
		}
	})

	t.Run("ReadErrorNotNotExist", func(t *testing.T) {
		dir := t.TempDir()
		// Make manifest.json a directory so os.ReadFile fails with a non-ErrNotExist error.
		if err := os.MkdirAll(filepath.Join(dir, "build", "manifest.json"), 0o755); err != nil {
			t.Fatal(err)
		}

		v := New(dir, "build")
		if _, err := v.Asset("app.js"); err == nil || errors.Is(err, ErrManifestNotFound) {
			t.Fatalf("expected non-ErrManifestNotFound read error, got %v", err)
		}
	})

	t.Run("InvalidManifestJSON", func(t *testing.T) {
		fsys := fstest.MapFS{
			"public/build/manifest.json": &fstest.MapFile{Data: []byte(`{bad json`)},
		}
		v := New("public", "build", fsys)
		if _, err := v.Asset("app.js"); err == nil {
			t.Fatal("expected JSON parse error")
		}
	})

	t.Run("MissingEntry", func(t *testing.T) {
		fsys := fstest.MapFS{
			"public/build/manifest.json": &fstest.MapFile{Data: []byte(sampleManifest)},
		}
		v := New("public", "build", fsys)

		if _, err := v.Asset("missing.js"); !errors.Is(err, ErrAssetNotFound) {
			t.Fatalf("expected ErrAssetNotFound from Asset, got %v", err)
		}
		if _, err := v.CSS("missing.js"); !errors.Is(err, ErrAssetNotFound) {
			t.Fatalf("expected ErrAssetNotFound from CSS, got %v", err)
		}
		if _, err := v.Preload("missing.js"); !errors.Is(err, ErrAssetNotFound) {
			t.Fatalf("expected ErrAssetNotFound from Preload, got %v", err)
		}
		if _, err := v.Tags("missing.js"); !errors.Is(err, ErrAssetNotFound) {
			t.Fatalf("expected ErrAssetNotFound from Tags, got %v", err)
		}
	})
}
