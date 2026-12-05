package vite_test

import (
	"fmt"
	"testing/fstest"

	"github.com/codedbyshoe/go-web/vite"
)

func ExampleNew() {
	fsys := fstest.MapFS{
		"public/build/.vite/manifest.json": &fstest.MapFile{
			Data: []byte(`{
				"resources/js/app.js": {
					"file": "assets/app-123.js",
					"css": ["assets/app-123.css"],
					"isEntry": true
				}
			}`),
		},
	}

	v := vite.New("public", "build", fsys)
	asset, _ := v.Asset("resources/js/app.js")
	css, _ := v.CSS("resources/js/app.js")
	fmt.Println(v.IsRunningHot(), asset, css)
	// Output:
	// false /build/assets/app-123.js [/build/assets/app-123.css]
}
