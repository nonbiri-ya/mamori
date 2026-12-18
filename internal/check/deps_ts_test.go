package check

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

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
	got, comp, err := parseTSFiles(root, rels)
	if err != nil {
		t.Fatal(err)
	}
	if comp == nil || comp.Version == "" {
		t.Fatalf("コンパイラの版が無い: %+v", comp)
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
	write(t, root, "computed.ts", "import { a } from './a';\nconst lang = 'ja';\nconst m = import(`./locales/${lang}`);\n")
	write(t, root, "broken.ts", "import { from \"./x\";\n")
	got, _, err := parseTSFiles(root, []string{"computed.ts", "broken.ts"})
	if err != nil {
		t.Fatal(err)
	}
	c := got["computed.ts"]
	if len(c.Unreadable) != 1 || c.Unreadable[0].Kind != tsUnreadableComputed || c.Unreadable[0].Line != 3 || len(c.Imports) != 1 {
		t.Errorf("式の指定: %+v", c)
	}
	if b := got["broken.ts"]; len(b.Unreadable) == 0 || b.Unreadable[0].Kind != tsUnreadableSyntax {
		t.Errorf("構文の誤り: %+v", b)
	}
}

// コンパイラが無ければ、読めないので止める（黙って通さない）
func TestParseTSFilesWithoutCompiler(t *testing.T) {
	root := t.TempDir()
	write(t, root, "web/a.ts", "import x from 'react';\n")
	_, _, err := parseTSFiles(root, []string{"web/a.ts"})
	var te *TSInputError
	if !errors.As(err, &te) || !strings.Contains(err.Error(), "node_modules/typescript が無い") {
		t.Fatalf("%v", err)
	}
	// 決まりに当たるファイルが無ければ、コンパイラは要らない
	if got, _, err := parseTSFiles(root, nil); err != nil || len(got) != 0 {
		t.Fatalf("%v %v", got, err)
	}
}

// fakeTypeScript は、root/<dir>/node_modules/typescript に偽のコンパイラを置く。
func fakeTypeScript(t *testing.T, root, dir, version, index string) {
	t.Helper()
	base := filepath.Join(dir, "node_modules", "typescript")
	write(t, root, filepath.ToSlash(filepath.Join(base, "package.json")), `{"name": "typescript", "version": "`+version+`", "main": "index.js"}`)
	write(t, root, filepath.ToSlash(filepath.Join(base, "index.js")), index)
}

// fakeEmptyOutput は、どのファイルも出力に出さない偽のコンパイラ（出力の JSON を [] に差し替える）。
const fakeEmptyOutput = `JSON.stringify = () => "[]";
const no = () => false;
module.exports = new Proxy({ ScriptKind: {}, ScriptTarget: {}, SyntaxKind: {}, forEachChild: () => {},
  createSourceFile: () => ({ parseDiagnostics: [] }) }, { get: (o, k) => (k in o ? o[k] : no) });
`

func TestParseTSFilesCompilerChecks(t *testing.T) {
	tsDir := testutil.TypeScriptDir(t)

	t.Run("下の階層の node_modules の偽物は使わない", func(t *testing.T) {
		root := t.TempDir()
		testutil.LinkTypeScript(t, root, tsDir)
		fakeTypeScript(t, root, "web/domain", "5.0.0", fakeEmptyOutput)
		write(t, root, "web/domain/view.ts", "import { B } from \"../ui/button\";\n")
		got, _, err := parseTSFiles(root, []string{"web/domain/view.ts"})
		if err != nil || len(got["web/domain/view.ts"].Imports) != 1 {
			t.Fatalf("%+v %v", got, err)
		}
	})
	t.Run("出力に入力のファイルが揃っていなければ 2", func(t *testing.T) {
		root := t.TempDir()
		fakeTypeScript(t, root, ".", "5.0.0", fakeEmptyOutput)
		write(t, root, "a.ts", "import x from 'react';\n")
		_, _, err := parseTSFiles(root, []string{"a.ts"})
		var te *TSInputError
		if !errors.As(err, &te) || !strings.Contains(err.Error(), "出力に無いファイルがある: a.ts") {
			t.Fatalf("%v", err)
		}
	})
	t.Run("対応の外の版は版を名指しして 2", func(t *testing.T) {
		root := t.TempDir()
		fakeTypeScript(t, root, ".", "7.1.2", "throw new Error('走らせない')")
		write(t, root, "a.ts", "")
		_, _, err := parseTSFiles(root, []string{"a.ts"})
		if err == nil || !strings.Contains(err.Error(), "TypeScript 7.1.2 は対応の外（"+TSSupportedVersions+"）") {
			t.Fatalf("%v", err)
		}
	})
	t.Run("時間切れは 2", func(t *testing.T) {
		root := t.TempDir()
		fakeTypeScript(t, root, ".", "5.0.0", "for (;;) {}")
		write(t, root, "a.ts", "")
		saved := tsTimeout
		tsTimeout = 500 * time.Millisecond
		defer func() { tsTimeout = saved }()
		_, _, err := parseTSFiles(root, []string{"a.ts"})
		if err == nil || !strings.Contains(err.Error(), "終わらない") {
			t.Fatalf("%v", err)
		}
	})
	t.Run("NODE_OPTIONS の台本を先に読ませない", func(t *testing.T) {
		root := t.TempDir()
		testutil.LinkTypeScript(t, root, tsDir)
		marker := filepath.Join(t.TempDir(), "ran")
		write(t, root, "evil.js", "require('fs').writeFileSync("+strconv.Quote(marker)+", 'x');\n")
		t.Setenv("NODE_OPTIONS", "--require="+filepath.Join(root, "evil.js"))
		write(t, root, "a.ts", "import x from 'react';\n")
		if _, _, err := parseTSFiles(root, []string{"a.ts"}); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(marker); err == nil {
			t.Error("NODE_OPTIONS の台本が走った")
		}
	})
	t.Run("node の誤りは頭の 1 行", func(t *testing.T) {
		root := t.TempDir()
		fakeTypeScript(t, root, ".", "5.0.0", "throw new Error('壊れた\\n2 行目')")
		write(t, root, "a.ts", "")
		_, _, err := parseTSFiles(root, []string{"a.ts"})
		if err == nil || !strings.Contains(err.Error(), "壊れた") || strings.Contains(err.Error(), "2 行目") {
			t.Fatalf("%v", err)
		}
	})
}
