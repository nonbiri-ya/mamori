package check

import (
	"errors"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/nonbiri-ya/mamori/internal/testutil"
)

func TestParseTSFiles(t *testing.T) {
	tsDir := testutil.TypeScriptDir(t)
	root := t.TempDir()
	testutil.LinkTypeScript(t, root, tsDir)
	files := map[string]string{
		// レビューのすり抜けの 5 つの形（正規表現の字句・バッククォートの正規表現・日本語の名前・動的な import・空白なし）
		"regex.ts":    "const trim = (s: string) => s.replace(/^\\/*/, \"\");\nimport { B } from \"../ui/button\";\n",
		"backtick.ts": "const re = /`/;\nimport { C } from \"./c\";\nconst t = `x`;\n",
		"unicode.ts":  "import { 税率 } from \"./tax\";\n",
		"dynamic.ts": "const a = import(`./tmpl`);\nconst b = require(`./req`);\nconst c = import(\"./comma\",);\n" +
			"const d = import(\"./opts\", { with: { type: \"json\" } });\n",
		"nospace.ts": "import{B}from\"./n1\";\nimport*as u from\"./n2\";\nimport\"./n3\";\nexport{B}from\"./n4\";\n",
		"others.tsx": "// import nope from \"commented\";\nconst s = \"import fake from 'in-string'\";\nimport type { T } from './types';\n" +
			"export * as ns from './ns';\nimport x = require('./eq');\ntype M = typeof import('./typeimp');\nobj.require('./not-require');\nconst el = <div/>;\n",
	}
	var rels []string
	for rel, src := range files {
		write(t, root, rel, src)
		rels = append(rels, rel)
	}
	got, err := parseTSFiles(root, rels)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string][]string{
		"regex.ts":    {"../ui/button"},
		"backtick.ts": {"./c"},
		"unicode.ts":  {"./tax"},
		"dynamic.ts":  {"./tmpl", "./req", "./comma", "./opts"},
		"nospace.ts":  {"./n1", "./n2", "./n3", "./n4"},
		"others.tsx":  {"./types", "./ns", "./eq", "./typeimp"},
	}
	for rel, w := range want {
		var specs []string
		for _, imp := range got[rel].Imports {
			specs = append(specs, imp.Spec)
		}
		if !reflect.DeepEqual(specs, w) {
			t.Errorf("%s: %q, want %q", rel, specs, w)
		}
	}
	if l := got["regex.ts"].Imports[0].Line; l != 2 {
		t.Errorf("行の番号 %d, want 2", l)
	}
}

func TestParseTSFilesUnreadable(t *testing.T) {
	tsDir := testutil.TypeScriptDir(t)
	root := t.TempDir()
	testutil.LinkTypeScript(t, root, tsDir)
	write(t, root, "computed.ts", "const lang = 'ja';\nconst m = import(`./locales/${lang}`);\n")
	write(t, root, "broken.ts", "import { from \"./x\";\n")
	_, err := parseTSFiles(root, []string{"computed.ts", "broken.ts"})
	var te *TSInputError
	if !errors.As(err, &te) || !strings.Contains(err.Error(), "computed.ts:2") || !strings.Contains(err.Error(), "broken.ts:1 構文の誤り") {
		t.Fatalf("%v", err)
	}
}

// コンパイラが無ければ、読めないので止める（黙って通さない）。node が無くても試せる
func TestParseTSFilesWithoutCompiler(t *testing.T) {
	root := t.TempDir()
	write(t, root, "web/a.ts", "import x from 'react';\n")
	_, err := parseTSFiles(root, []string{"web/a.ts"})
	var te *TSInputError
	if !errors.As(err, &te) || !strings.Contains(err.Error(), "node_modules/typescript が無い") {
		t.Fatalf("%v", err)
	}
	// 決まりに当たるファイルが無ければ、コンパイラは要らない
	if got, err := parseTSFiles(root, nil); err != nil || len(got) != 0 {
		t.Fatalf("%v %v", got, err)
	}
}

// 下のディレクトリの node_modules を、近いものから使う
func TestFindTypeScript(t *testing.T) {
	root := t.TempDir()
	write(t, root, "web/node_modules/typescript/package.json", "{}")
	write(t, root, "node_modules/typescript/package.json", "{}")
	if got := findTypeScript(root, "web/src/a.ts"); got != filepath.Join(root, "web", "node_modules", "typescript") {
		t.Errorf("%s", got)
	}
	if got := findTypeScript(root, "api/a.ts"); got != filepath.Join(root, "node_modules", "typescript") {
		t.Errorf("%s", got)
	}
}
