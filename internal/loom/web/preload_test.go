package web

import (
	"strings"
	"testing"
	"testing/fstest"
)

func TestModulePreload(t *testing.T) {
	fsys := fstest.MapFS{
		"ui/next/js/app/main.js": {Data: []byte("import { a } from './a.js';\nimport {\n  b,\n} from '../core/b.js';\nimport 'preact';\nconst lazy = () => import('./lazy.js');\n")},
		"ui/next/js/app/a.js":    {Data: []byte("export { b } from '../core/b.js';\n")},
		"ui/next/js/core/b.js":   {Data: []byte("export const b = 1;\n")},
		"ui/next/js/app/lazy.js": {Data: []byte("export const x = 1;\n")},
	}
	html := []byte(`<script type="importmap">{"imports":{"preact":"/next/vendor/preact.mjs"}}</script>` + "\n" + `<script type="module" src="/next/js/app/main.js"></script>`)
	out := string(withModulePreload(html, fsys))
	for _, want := range []string{"/next/js/app/a.js", "/next/js/core/b.js", "/next/vendor/preact.mjs"} {
		if !strings.Contains(out, `<link rel="modulepreload" href="`+want+`">`) {
			t.Fatalf("missing %s in\n%s", want, out)
		}
	}
	if strings.Contains(out, "lazy.js") || strings.Contains(out, `href="/next/js/app/main.js"`) {
		t.Fatalf("dynamic import or entry preloaded:\n%s", out)
	}
	if strings.Index(out, "modulepreload") > strings.Index(out, `type="module"`) {
		t.Fatal("preload links must come before the entry script")
	}
}
