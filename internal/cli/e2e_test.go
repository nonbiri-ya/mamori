package cli

// 通しの試験: 一時ディレクトリに合成のリポジトリ（Go のモジュール・TS・SQL・git）を作り、mamori のコマンドを流す。

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nonbiri-ya/mamori/internal/testutil"
)

const e2eConfig = `version: 1
components:
  - name: engine
    description: 帳簿の計算。I/O を持たない
    paths: ["app/engine/**"]
    design: ["docs/design.md#エンジン"]
  - name: store
    paths: ["app/store/**", "db/**"]
  - name: app
    paths: ["app/go.mod", "app/main.go"]
  - name: web-domain
    paths: ["web/domain/**"]
  - name: web-ui
    paths: ["web/ui/**"]
  - name: docs
    paths: ["docs/**"]
owners:
  generated: ["**/*.gen.go"]
  exclude: ["README.md", ".gitignore"]
deps:
  go:
    dir: app
    rules:
      - from: ["ex.com/app/engine/**"]
        deny: ["database/sql", "net/http"]
        reason: エンジンは I/O を持たない
        transitive: true
      - from: ["ex.com/app/engine/**"]
        deny: ["ex.com/app/store/**"]
        reason: 層は下向き
guards:
  - name: TestClosedYear
    package: ex.com/app/engine
    reason: 締めた年度は変えない
    component: engine
  - name: TestBalance
    package: ex.com/app/engine
    reason: 貸借が合う
    component: engine
`

// e2eTSSection は TS の決まり。TypeScript のコンパイラが要るので、TS の試験だけで足す。
const e2eTSSection = `  ts:
    rules:
      - from: ["web/domain/**"]
        deny: ["react", "web/ui/**"]
        reason: 決まりの層は画面を知らない
`

// withTS は設定に TS の決まりを足す。
func withTS(cfg string) string {
	return strings.Replace(cfg, "guards:\n", e2eTSSection+"guards:\n", 1)
}

var e2eFiles = map[string]string{
	".gitignore":     "node_modules/\n",
	".mamori.yaml":   e2eConfig,
	"README.md":      "テスト用の合成のリポジトリ\n",
	"docs/design.md": "# 設計\n## エンジン\n",
	"app/go.mod":     "module ex.com/app\n\ngo 1.22\n",
	"app/main.go":    "package main\n\nimport _ \"ex.com/app/store\"\n\nfunc main() {}\n",
	"app/engine/engine.go": `package engine

// Balance は貸借の差を返す。
func Balance(debit, credit int) int { return debit - credit }
`,
	"app/engine/engine_test.go": `package engine

import "testing"

func TestClosedYear(t *testing.T) {}

func TestBalance(t *testing.T) {
	if Balance(1, 1) != 0 {
		t.Fatal("合わない")
	}
}
`,
	"app/store/store.go":   "package store\n\nimport \"database/sql\"\n\nvar DB *sql.DB\n",
	"app/store/api.gen.go": "package store\n",
	"db/001.sql":           "create table entries (id integer primary key);\n",
	"web/domain/entry.ts":  "import { z } from \"./schema\";\nexport const x = z;\n",
	"web/domain/schema.ts": "export const z = 1;\n",
	"web/ui/button.tsx":    "import React from 'react';\nexport const B = () => null;\n",
}

type repo struct {
	t    *testing.T
	root string
}

func newRepo(t *testing.T) *repo {
	t.Helper()
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go が無い")
	}
	r := &repo{t: t, root: t.TempDir()}
	r.git("init", "-q", "-b", "develop")
	r.write("README.md", e2eFiles["README.md"])
	r.git("add", "-A")
	r.git("commit", "-q", "-m", "mamori を入れる前")
	for p, c := range e2eFiles {
		r.write(p, c)
	}
	r.git("add", "-A")
	r.git("commit", "-q", "-m", "合成のリポジトリ")
	return r
}

func (r *repo) write(rel, content string) {
	r.t.Helper()
	p := filepath.Join(r.root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		r.t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		r.t.Fatal(err)
	}
}

func (r *repo) git(args ...string) {
	r.t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = r.root
	// 手元の git の名義・設定に触れない
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1",
		"GIT_AUTHOR_NAME=テスト太郎", "GIT_AUTHOR_EMAIL=test@example.invalid",
		"GIT_COMMITTER_NAME=テスト太郎", "GIT_COMMITTER_EMAIL=test@example.invalid")
	if out, err := cmd.CombinedOutput(); err != nil {
		r.t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

// reset は作業ツリーをコミットの時点に戻す。
func (r *repo) reset() {
	r.git("checkout", "-q", "--", ".")
	r.git("clean", "-qfd")
}

// testJSON は合成のモジュールで go test -json を流し、出力のファイルを返す。
func (r *repo) testJSON() string {
	r.t.Helper()
	cmd := exec.Command("go", "test", "-json", "-count=1", "./...")
	cmd.Dir = filepath.Join(r.root, "app")
	out, _ := cmd.Output() // 試験が落ちても出力は読む
	f := filepath.Join(r.t.TempDir(), "test.json")
	if err := os.WriteFile(f, out, 0o644); err != nil {
		r.t.Fatal(err)
	}
	return f
}

func (r *repo) run(args ...string) (int, string, string) {
	r.t.Helper()
	var stdout, stderr bytes.Buffer
	code := Run(append(args, "-C", r.root), strings.NewReader(""), &stdout, &stderr)
	return code, stdout.String(), stderr.String()
}

func (r *repo) expect(wantCode int, wantOut []string, args ...string) string {
	r.t.Helper()
	code, out, errOut := r.run(args...)
	if code != wantCode {
		r.t.Fatalf("mamori %v: 終了の番号 %d, want %d\nstdout:\n%s\nstderr:\n%s", args, code, wantCode, out, errOut)
	}
	for _, w := range wantOut {
		if !strings.Contains(out+errOut, w) {
			r.t.Errorf("mamori %v: 出力に %q が無い\nstdout:\n%s\nstderr:\n%s", args, w, out, errOut)
		}
	}
	return out
}

func TestE2E(t *testing.T) {
	r := newRepo(t)
	r.expect(0, []string{"足した: db/001.sql"}, "pin", "db/001.sql")
	r.git("add", "-A")
	r.git("commit", "-q", "-m", "SQL を固定")

	t.Run("今のコードは通る", func(t *testing.T) {
		r.t = t
		r.expect(0, []string{"[通る] deps", "[通る] pins", "[通る] guards", "[通る] owners", "結果: 通る"}, "check", "--test-json", r.testJSON())
	})

	cases := []struct {
		name   string
		mutate func()
		want   []string
	}{
		{"エンジンが database/sql を import", func() {
			r.write("app/engine/io.go", "package engine\n\nimport _ \"database/sql\"\n")
		}, []string{"[落ちる] deps", "app/engine/io.go", "database/sql を import", "理由: エンジンは I/O を持たない"}},
		{"エンジンが保存の層を通して間接に database/sql を使う", func() {
			r.write("app/engine/io.go", "package engine\n\nimport _ \"ex.com/app/store\"\n")
		}, []string{"ex.com/app/store を import", "理由: 層は下向き", "database/sql を間接に使っている"}},
		{"読めない Go のファイルは黙って通さない", func() {
			r.write("app/engine/broken.go", "package engine\n\nimport (\n")
		}, []string{"[落ちる] deps", "Go のファイルを読めない"}},
		// ビルドの条件（タグ・OS・cgo）で外れるファイルも読む。機械と環境で結果を変えない
		{"ビルドのタグの付いたファイル", func() {
			r.write("app/engine/io_prod.go", "//go:build prod\n\npackage engine\n\nimport _ \"database/sql\"\n")
		}, []string{"app/engine/io_prod.go", "database/sql を import"}},
		{"ほかの OS のファイル", func() {
			r.write("app/engine/io_windows.go", "package engine\n\nimport _ \"net/http\"\n")
		}, []string{"app/engine/io_windows.go", "net/http を import"}},
		{"cgo のファイル", func() {
			r.write("app/engine/io_cgo.go", "package engine\n\n// #include <stdlib.h>\nimport \"C\"\nimport _ \"database/sql\"\n")
		}, []string{"app/engine/io_cgo.go", "database/sql を import"}},
		{"全部のファイルにタグの付いたパッケージ", func() {
			r.write("app/engine/sub/sub.go", "//go:build never\n\npackage sub\n\nimport _ \"database/sql\"\n")
		}, []string{"app/engine/sub/sub.go", "ex.com/app/engine/sub が database/sql を import"}},
		{"タグの付いたファイルを通した間接の依存", func() {
			r.write("app/engine/io.go", "package engine\n\nimport _ \"ex.com/app/engine/sub\"\n")
			r.write("app/engine/sub/sub.go", "//go:build never\n\npackage sub\n\nimport _ \"net/http\"\n")
		}, []string{"ex.com/app/engine が net/http を間接に使っている"}},
		{"固定した SQL の書き換え", func() {
			r.write("db/001.sql", "create table entries (id integer primary key, memo text);\n")
		}, []string{"[落ちる] pins", "db/001.sql: 固定したファイルが書き換わった"}},
		{"固定した SQL の消し", func() {
			if err := os.Remove(filepath.Join(r.root, "db/001.sql")); err != nil {
				t.Fatal(err)
			}
		}, []string{"db/001.sql: 固定したファイルが消えた"}},
		{"守りの試験に skip", func() {
			r.write("app/engine/engine_test.go", strings.Replace(e2eFiles["app/engine/engine_test.go"], "func TestClosedYear(t *testing.T) {}", "func TestClosedYear(t *testing.T) { t.Skip(\"後で\") }", 1))
		}, []string{"[落ちる] guards", "TestClosedYear: skip された"}},
		{"守りの試験のサブテストだけ skip", func() {
			r.write("app/engine/engine_test.go", strings.Replace(e2eFiles["app/engine/engine_test.go"], "func TestClosedYear(t *testing.T) {}",
				"func TestClosedYear(t *testing.T) {\n\tt.Run(\"締めた年度\", func(t *testing.T) { t.Skip(\"後で\") })\n\tt.Run(\"開いた年度\", func(t *testing.T) {})\n}", 1))
		}, []string{"TestClosedYear: サブテストが skip された"}},
		{"守りの試験の名前を変える", func() {
			r.write("app/engine/engine_test.go", strings.Replace(e2eFiles["app/engine/engine_test.go"], "TestBalance", "TestBalanceRenamed", 1))
		}, []string{"TestBalance: 流れていない", "理由: 貸借が合う"}},
		{"持ち主の無いパッケージを足す", func() {
			r.write("app/util/util.go", "package util\n")
		}, []string{"[落ちる] owners", "app/util/util.go: どの部品にも属さない"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r.t = t
			defer r.reset()
			c.mutate()
			r.expect(1, append([]string{"結果: 落ちる"}, c.want...), "check", "--test-json", r.testJSON())
		})
	}

	t.Run("生成物は持ち主が無くても通る", func(t *testing.T) {
		r.t = t
		defer r.reset()
		r.write("app/other/x.gen.go", "package other\n")
		r.expect(0, nil, "check", "--only", "owners")
	})

	t.Run("JSON の出力", func(t *testing.T) {
		r.t = t
		defer r.reset()
		r.write("app/engine/io.go", "package engine\n\nimport _ \"net/http\"\n")
		out := r.expect(1, nil, "check", "--only", "deps,owners", "--json")
		var rep checkReport
		if err := json.Unmarshal([]byte(out), &rep); err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		if rep.OK || len(rep.Results) != 2 || rep.Results[0].Check != "deps" || rep.Results[0].Findings[0].Subject != "net/http" {
			t.Fatalf("%+v", rep)
		}
	})

	t.Run("guards は入力が無ければ飛ばし、--strict なら落ちる", func(t *testing.T) {
		r.t = t
		r.expect(0, []string{"[飛ばした] guards"}, "check", "--only", "guards")
		r.expect(1, []string{"[落ちる] guards", "--test-json"}, "check", "--only", "guards", "--strict")
	})

	t.Run("標準入力の go test -json", func(t *testing.T) {
		r.t = t
		var stdout, stderr bytes.Buffer
		code := Run([]string{"check", "--only", "guards", "--test-json", "-", "-C", r.root}, strings.NewReader("ok\tex.com/app/engine\n"), &stdout, &stderr)
		if code != 1 || !strings.Contains(stdout.String(), "0 件") {
			t.Fatalf("%d\n%s%s", code, stdout.String(), stderr.String())
		}
	})

	t.Run("設定の誤りは 2", func(t *testing.T) {
		r.t = t
		defer r.reset()
		r.write(".mamori.yaml", strings.Replace(e2eConfig, "reason: 層は下向き", "reason: \"\"", 1))
		r.expect(2, []string{"設定の誤り", "reason"}, "check")
		r.write(".mamori.yaml", "version: 1\nunknown_key: 1\n")
		r.expect(2, []string{"設定の誤り"}, "check")
		r.write(".mamori/pins.txt", "abc\n")
		r.write(".mamori.yaml", e2eConfig)
		r.expect(2, []string{"固定したファイルの表"}, "check", "--only", "pins")
	})

	t.Run("使い方の誤りは 2", func(t *testing.T) {
		r.t = t
		if out := r.expect(0, nil, "check", "-h"); !strings.Contains(out, "使い方") {
			t.Errorf("-h が使い方を出さない: %q", out)
		}
		if _, _, errOut := r.run("check", "--only", "nope"); strings.Contains(errOut, "検査ができない") {
			t.Errorf("使い方の誤りに「検査ができない」が付く: %q", errOut)
		}
		var er errorReport
		if err := json.Unmarshal([]byte(r.expect(2, nil, "contract", "--json")), &er); err != nil || er.OK || er.Exit != 2 || er.Error == "" {
			t.Errorf("--json の誤り: %+v %v", er, err)
		}
		r.expect(2, []string{"--only"}, "check", "--only", "nope")
		r.expect(2, []string{"--base"}, "diff")
		r.expect(2, []string{"1 つ"}, "contract")
		var stdout, stderr bytes.Buffer
		if code := Run([]string{"nope"}, nil, &stdout, &stderr); code != 2 {
			t.Fatalf("知らないコマンド: %d", code)
		}
	})

	t.Run("書き換えた固定のファイルは pin で上書きできない", func(t *testing.T) {
		r.t = t
		defer r.reset()
		r.write("db/001.sql", "drop table entries;\n")
		r.expect(1, []string{"書き換えは認めない"}, "pin", "db/001.sql")
	})

	t.Run("表の変更を PR の文に出す", func(t *testing.T) {
		r.t = t
		defer r.reset()
		r.expect(0, []string{"変更なし"}, "diff", "--base", "HEAD")
		r.write("db/002.sql", "create table b (id integer);\n")
		r.expect(0, nil, "pin", "db/002.sql")
		r.write(".mamori.yaml", strings.Replace(strings.Replace(e2eConfig,
			"  - name: TestBalance\n    package: ex.com/app/engine\n    reason: 貸借が合う\n    component: engine\n", "", 1),
			"reason: 層は下向き", "reason: 層は下向き（変えた）", 1))
		out := r.expect(1, []string{"基点 `HEAD`", "守りを緩めうる変更が 2 件", "| 固定したファイル | 足した | `db/002.sql`", "| 守りの試験 | 消した | `ex.com/app/engine TestBalance`", "| 依存の決まり（Go） | 変えた |"}, "diff", "--base", "HEAD")
		if strings.Contains(out, "db/001.sql") {
			t.Errorf("変えていない表が出た:\n%s", out)
		}
		var got struct {
			Changes []struct{ Table, Kind, Key string }
		}
		var gotJSON struct {
			Loosening int
			Changes   []struct{ Table, Kind, Key string }
		}
		if err := json.Unmarshal([]byte(r.expect(1, nil, "diff", "--base", "HEAD", "--json")), &gotJSON); err != nil || len(gotJSON.Changes) != 3 || gotJSON.Loosening != 2 {
			t.Fatalf("%+v %v", gotJSON, err)
		}
		if err := json.Unmarshal([]byte(r.expect(1, nil, "diff", "--base", "HEAD", "--json")), &got); err != nil || len(got.Changes) != 3 {
			t.Fatalf("%+v %v", got, err)
		}
		r.expect(2, []string{"基点"}, "diff", "--base", "no-such-ref")
	})

	t.Run("基点に設定が無ければ全部が足したになる", func(t *testing.T) {
		r.t = t
		r.expect(0, []string{"| 固定したファイル | 足した | `db/001.sql`", "| 持ち主の表（部品） | 足した | `engine`"}, "diff", "--base", "HEAD~2")
	})

	t.Run("ファイルの決まり", func(t *testing.T) {
		r.t = t
		r.expect(0, []string{
			"## app/engine/engine.go の決まり", "部品: engine（帳簿の計算。I/O を持たない）", "Go のパッケージ: ex.com/app/engine",
			"使ってはいけない（間接も）: database/sql・net/http — エンジンは I/O を持たない",
			"TestClosedYear — 締めた年度は変えない", "docs/design.md#エンジン",
		}, "contract", "app/engine/engine.go")
		r.expect(0, []string{"これを使ってはいけない所: ex.com/app/engine/** — 層は下向き"}, "contract", "app/store/store.go")
		r.expect(0, []string{"固定したファイル"}, "contract", "db/001.sql")
		r.expect(0, []string{"部品: なし（持ち主の検査の対象外）"}, "contract", "README.md")
		var c struct {
			Components []string
			Guards     []struct{ Name string }
			Pinned     bool
		}
		if err := json.Unmarshal([]byte(r.expect(0, nil, "contract", "app/engine/engine.go", "--json")), &c); err != nil || len(c.Guards) != 2 || c.Components[0] != "engine" || c.Pinned {
			t.Fatalf("%+v %v", c, err)
		}
	})
}

// commitConfig は設定を書き換えてコミットする（diff --base の基点を作る）。
func (r *repo) commitConfig(cfg, msg string) {
	r.t.Helper()
	r.write(".mamori.yaml", cfg)
	r.git("add", "-A")
	r.git("commit", "-q", "-m", msg)
}

// 検査の範囲を変える設定（tests・dir）と、当たらない決まり
func TestE2EScope(t *testing.T) {
	r := newRepo(t)
	testsCfg := strings.Replace(e2eConfig, "    dir: app\n", "    dir: app\n    tests: true\n", 1)
	r.commitConfig(testsCfg, "試験のファイルも見る")

	t.Run("tests: true なら試験のファイルの import と、その先の間接も見る", func(t *testing.T) {
		r.t = t
		defer r.reset()
		r.write("app/engine/store_test.go", "package engine\n\nimport _ \"ex.com/app/store\"\n")
		r.expect(1, []string{"app/engine/store_test.go", "ex.com/app/store を import", "database/sql を間接に使っている"}, "check", "--only", "deps")
	})

	t.Run("tests を外すと diff --base に出る", func(t *testing.T) {
		r.t = t
		defer r.reset()
		r.write(".mamori.yaml", e2eConfig)
		r.expect(1, []string{"守りを緩めうる変更が 1 件", "| 検査の範囲の設定 | 変えた | `deps.go.tests` | true | false |"}, "diff", "--base", "HEAD")
	})

	t.Run("dir を Go のパッケージの無い所へ変えると落ち、diff --base に出る", func(t *testing.T) {
		r.t = t
		defer r.reset()
		r.write("tools/go.mod", "module ex.com/tools\n\ngo 1.22\n")
		r.write(".mamori.yaml", strings.Replace(strings.Replace(testsCfg, "dir: app", "dir: tools", 1),
			"paths: [\"docs/**\"]", "paths: [\"docs/**\", \"tools/**\"]", 1))
		r.expect(1, []string{"[落ちる] deps", "Go のパッケージが 0"}, "check", "--only", "deps")
		r.expect(1, []string{"| 検査の範囲の設定 | 変えた | `deps.go.dir` | app | tools |"}, "diff", "--base", "HEAD")
	})

	t.Run("from がどれにも当たらない決まりは設定の誤り", func(t *testing.T) {
		r.t = t
		defer r.reset()
		r.write(".mamori.yaml", strings.Replace(e2eConfig, `from: ["ex.com/app/engine/**"]`, `from: ["ex.com/app/enigne/**"]`, 1))
		r.expect(2, []string{"設定の誤り", "deps.go.rules[0]", "当たらない"}, "check", "--only", "deps")
	})

	t.Run("どのパスにも当たらない形の glob は設定の誤り", func(t *testing.T) {
		r.t = t
		defer r.reset()
		r.write(".mamori.yaml", strings.Replace(e2eConfig, `deny: ["ex.com/app/store/**"]`, `deny: ["ex.com/app/store/"]`, 1))
		r.expect(2, []string{"設定の誤り", "空の階層"}, "check")
	})
}

// TS の決まり。対象のリポジトリの TypeScript のコンパイラで読む
func TestE2ETS(t *testing.T) {
	tsDir := testutil.TypeScriptDir(t)
	r := newRepo(t)
	testutil.LinkTypeScript(t, r.root, tsDir)
	r.commitConfig(withTS(e2eConfig), "TS の決まり")
	r.expect(0, []string{"TS のファイル 2（決まり 1、TypeScript ", "結果: 通る"}, "check", "--only", "deps,owners")

	cases := []struct{ name, src, want string }{
		{"相対の import", "// import x from 'react'\nimport { B } from \"../ui/button\";\n", "web/domain/view.ts:2"},
		{"正規表現のあと", "const trim = (s: string) => s.replace(/^\\/*/, \"\");\nimport { B } from \"../ui/button\";\n", "web/domain/view.ts:2"},
		{"日本語の名前", "import { 税率 } from \"../ui/button\";\n", "web/domain/view.ts:1"},
		{"テンプレートの動的な import", "const m = import(`../ui/button`);\n", "web/domain/view.ts:1"},
		{"空白なし", "import{B}from\"../ui/button\";\n", "web/domain/view.ts:1"},
		{"拡張子付き", "import { B } from \"../ui/button.js\";\n", "web/domain/view.ts:1"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r.t = t
			defer r.reset()
			r.write("web/domain/view.ts", c.src)
			r.expect(1, []string{c.want, "を import している", "理由: 決まりの層は画面を知らない"}, "check", "--only", "deps")
		})
	}

	t.Run("式で組み立てた指定はそのファイルの注意にして続け、exclude で消える", func(t *testing.T) {
		r.t = t
		defer r.reset()
		r.write("web/domain/i18n.ts", "export const load = (l: string) => import(`./locales/${l}.json`);\n")
		r.write("web/domain/view.ts", "import { B } from \"../ui/button\";\n")
		r.write("app/util/util.go", "package util\n")
		out := r.expect(1, []string{"注意: web/domain/i18n.ts:1", "web/domain/view.ts:1", "[落ちる] owners", "app/util/util.go"}, "check", "--only", "deps,pins,owners")
		if strings.Contains(out, "検査ができない") {
			t.Errorf("式の指定で検査が止まった:\n%s", out)
		}
		r.write(".mamori.yaml", strings.Replace(withTS(e2eConfig), "  ts:\n", "  ts:\n    exclude: [\"web/domain/i18n.ts\"]\n", 1))
		if out := r.expect(1, nil, "check", "--only", "deps"); strings.Contains(out, "注意") {
			t.Errorf("exclude に入れても注意が残る:\n%s", out)
		}
		r.expect(1, []string{"| 検査の範囲の設定 | 変えた | `deps.ts.exclude` | なし | web/domain/i18n.ts |"}, "diff", "--base", "HEAD")
	})

	t.Run("構文の誤りは 2 でも、ほかの検査の結果を出す", func(t *testing.T) {
		r.t = t
		defer r.reset()
		r.write("web/domain/view.ts", "import { from \"../ui/button\";\n")
		r.write("app/util/util.go", "package util\n")
		r.expect(2, []string{"[検査ができない] deps", "web/domain/view.ts:1 構文の誤り", "[落ちる] owners", "app/util/util.go"}, "check", "--only", "deps,owners")
	})

	t.Run("下の階層の偽のコンパイラは使わない", func(t *testing.T) {
		r.t = t
		defer r.reset()
		r.write("web/domain/node_modules/typescript/package.json", `{"name": "typescript", "version": "5.0.0", "main": "index.js"}`)
		r.write("web/domain/node_modules/typescript/index.js", "process.stdout.write('[]'); process.exit(0);\n")
		r.write("web/domain/view.ts", "import { B } from \"../ui/button\";\n")
		r.expect(1, []string{"web/domain/view.ts:1", "../ui/button を import"}, "check", "--only", "deps")
	})

	t.Run("ファイルの決まり", func(t *testing.T) {
		r.t = t
		r.expect(0, []string{"これを使ってはいけない所: web/domain/**"}, "contract", "web/ui/button.tsx")
	})

	t.Run("コンパイラが無ければ 2（黙って通さない）", func(t *testing.T) {
		r.t = t
		if err := os.Remove(filepath.Join(r.root, "node_modules", "typescript")); err != nil {
			t.Fatal(err)
		}
		r.expect(2, []string{"[検査ができない] deps", "node_modules/typescript が無い"}, "check", "--only", "deps")
	})
}

// コンパイラを用意しない機械でも、TS の決まりがあれば止まることを確かめる
func TestE2ETSWithoutCompiler(t *testing.T) {
	r := newRepo(t)
	r.commitConfig(withTS(e2eConfig), "TS の決まり")
	r.expect(2, []string{"[検査ができない] deps", "設定のある根に node_modules/typescript が無い", "[通る] pins", "[通る] owners"}, "check")
	r.expect(0, nil, "check", "--only", "pins,owners")
}

// Go の読めない外のパッケージ・ビルドに入らない台本・除外・go.mod の読み
func TestE2EGoEdges(t *testing.T) {
	r := newRepo(t)

	t.Run("決まりと関わらない所の読めない外のパッケージは注意", func(t *testing.T) {
		r.t = t
		defer r.reset()
		r.write("app/store/dom_js.go", "package store\n\nimport _ \"syscall/js\"\n")
		out := r.expect(0, []string{"[通る] deps", "注意: syscall/js を go list で読めない"}, "check", "--only", "deps,pins,owners")
		if strings.Contains(out, "検査ができない") {
			t.Errorf("%s", out)
		}
	})

	t.Run("間接の決まりから辿れる読めない外のパッケージは 2 でも、ほかの検査の結果を出す", func(t *testing.T) {
		r.t = t
		defer r.reset()
		r.write("app/engine/dom_js.go", "package engine\n\nimport _ \"syscall/js\"\n")
		r.write("app/util/util.go", "package util\n")
		r.expect(2, []string{"[検査ができない] deps", "syscall/js（ex.com/app/engine から辿る）", "[落ちる] owners", "app/util/util.go"}, "check", "--only", "deps,owners")
		// そのファイルを外せば通る
		r.write(".mamori.yaml", strings.Replace(e2eConfig, "    dir: app\n", "    dir: app\n    exclude: [\"app/engine/*_js.go\"]\n", 1))
		r.expect(0, []string{"[通る] deps"}, "check", "--only", "deps")
		r.expect(1, []string{"| 検査の範囲の設定 | 変えた | `deps.go.exclude` | なし | app/engine/*_js.go |"}, "diff", "--base", "HEAD")
	})

	t.Run("//go:build ignore の台本は読まない", func(t *testing.T) {
		r.t = t
		defer r.reset()
		r.write("app/engine/gen.go", "//go:build ignore\n\npackage main\n\nimport _ \"net/http\"\n")
		r.expect(0, []string{"[通る] deps"}, "check", "--only", "deps")
		// ignore だけでない式は読む
		r.write("app/engine/gen.go", "//go:build ignore || linux\n\npackage engine\n\nimport _ \"net/http\"\n")
		r.expect(1, []string{"app/engine/gen.go", "net/http を import"}, "check", "--only", "deps")
	})

	t.Run("from の並びの 1 つだけが当たらないのも設定の誤り", func(t *testing.T) {
		r.t = t
		defer r.reset()
		r.write(".mamori.yaml", strings.Replace(e2eConfig, `from: ["ex.com/app/engine/**"]`, `from: ["ex.com/app/engine/**", "ex.com/app/enigne/**"]`, 1))
		r.expect(2, []string{"[検査ができない] deps", "from[1]: ex.com/app/enigne/** が Go のパッケージのどれにも当たらない"}, "check", "--only", "deps")
	})

	t.Run("go.mod の module の行のコメント", func(t *testing.T) {
		r.t = t
		defer r.reset()
		r.write("app/go.mod", "module ex.com/app // 合成\n\ngo 1.22\n")
		r.expect(0, []string{"[通る] deps"}, "check", "--only", "deps")
	})
}
