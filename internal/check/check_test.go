package check

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/nonbiri-ya/mamori/internal/config"
)

func mustConfig(t *testing.T, y string) *config.Config {
	t.Helper()
	c, err := config.Parse([]byte(y))
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func write(t *testing.T, root, rel, content string) {
	t.Helper()
	p := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestCheckOwners(t *testing.T) {
	cfg := mustConfig(t, `
version: 1
components:
  - name: a
    paths: ["src/a/**"]
  - name: b
    paths: ["src/**"]
    exclude: ["src/a/**", "src/c/**", "src/c2/**"]
  - name: c
    paths: ["src/c/**", "src/c2/x.go"]
  - name: d
    paths: ["src/c2/**"]
owners:
  generated: ["**/*.gen.go"]
  exclude: ["README.md"]
`)
	files := []string{".mamori.yaml", ".mamori/pins.txt", "README.md", "src/a/x.go", "src/b.go", "src/c/y.go", "src/c2/x.go", "gen/z.gen.go", "tools/t.go"}
	r := CheckOwners(cfg, files)
	if r.Status != StatusFail || len(r.Findings) != 2 {
		t.Fatalf("%+v", r)
	}
	if r.Findings[0].Path != "src/c2/x.go" || r.Findings[0].Subject != "c,d" || !strings.Contains(r.Findings[0].Message, "持ち主が 2 つ") {
		t.Errorf("持ち主が 2 つ: %+v", r.Findings[0])
	}
	if r.Findings[1].Path != "tools/t.go" || !strings.Contains(r.Findings[1].Message, "どの部品にも属さない") {
		t.Errorf("持ち主が無い: %+v", r.Findings[1])
	}
}

func TestPins(t *testing.T) {
	root := t.TempDir()
	cfg := mustConfig(t, "version: 1\n")
	write(t, root, "db/001.sql", "create table a (id int);\n")
	write(t, root, "db/002.sql", "create table b (id int);\n")
	res, err := AddPins(root, root, cfg, []string{"db"})
	if err != nil || len(res) != 2 || res[0].Status != "added" {
		t.Fatalf("AddPins = %+v, %v", res, err)
	}
	// 同じ中身なら何度足しても変わらない
	if res, err = AddPins(root, filepath.Join(root, "db"), cfg, []string{"001.sql"}); err != nil || res[0].Status != "unchanged" {
		t.Fatalf("2 回目の AddPins = %+v, %v", res, err)
	}
	if r, err := CheckPins(root, cfg); err != nil || r.Status != StatusOK {
		t.Fatalf("CheckPins = %+v, %v", r, err)
	}
	write(t, root, "db/001.sql", "create table a (id int, x int);\n")
	if err := os.Remove(filepath.Join(root, "db/002.sql")); err != nil {
		t.Fatal(err)
	}
	r, err := CheckPins(root, cfg)
	if err != nil || r.Status != StatusFail || len(r.Findings) != 2 {
		t.Fatalf("CheckPins = %+v, %v", r, err)
	}
	if !strings.Contains(r.Findings[0].Message, "書き換わった") || !strings.Contains(r.Findings[1].Message, "消えた") {
		t.Errorf("%+v", r.Findings)
	}
	// 書き換えたファイルを表の上書きで黙らせることはできない
	if _, err := AddPins(root, root, cfg, []string{"db/001.sql"}); err == nil || !strings.Contains(err.Error(), "書き換えは認めない") {
		t.Errorf("書き換えた後の AddPins = %v", err)
	}
	if _, err := AddPins(root, root, cfg, []string{"../x"}); err == nil {
		t.Error("リポジトリの外を固定できた")
	}
}

func TestParsePinsErrors(t *testing.T) {
	sum := strings.Repeat("a", 64)
	for _, bad := range []string{"xyz  a.sql\n", strings.Repeat("g", 64) + "  a.sql\n", sum + "  a.sql\n" + sum + "  a.sql\n", sum + " a.sql\n"} {
		if _, err := ParsePins([]byte(bad)); err == nil || !config.IsConfigError(err) {
			t.Errorf("ParsePins(%q) = %v", bad, err)
		}
	}
	pins, err := ParsePins([]byte("# 説明\n\n" + sum + "  a b.sql\r\n"))
	if err != nil || len(pins) != 1 || pins[0].Path != "a b.sql" {
		t.Fatalf("%+v %v", pins, err)
	}
	back, err := ParsePins(FormatPins(pins))
	if err != nil || !reflect.DeepEqual(back, pins) {
		t.Fatalf("書いて読み直すと変わる: %+v %v", back, err)
	}
}

const guardsCfg = `
version: 1
guards:
  - name: TestPass
    reason: r1
  - name: TestSkip
    reason: r2
  - name: TestGone
    reason: r3
  - name: TestFail
    reason: r4
  - name: TestOther
    package: ex.com/m/a
    reason: r5
  - name: TestSub/case
    reason: r6
`

const testJSON = `{"Action":"start","Package":"ex.com/m/a"}
{"Action":"run","Package":"ex.com/m/a","Test":"TestPass"}
{"Action":"pass","Package":"ex.com/m/a","Test":"TestPass"}
{"Action":"run","Package":"ex.com/m/a","Test":"TestSkip"}
{"Action":"skip","Package":"ex.com/m/a","Test":"TestSkip"}
{"Action":"run","Package":"ex.com/m/a","Test":"TestFail"}
{"Action":"fail","Package":"ex.com/m/a","Test":"TestFail"}
{"Action":"run","Package":"ex.com/m/b","Test":"TestOther"}
{"Action":"pass","Package":"ex.com/m/b","Test":"TestOther"}
{"Action":"run","Package":"ex.com/m/a","Test":"TestSub/case"}
{"Action":"pass","Package":"ex.com/m/a","Test":"TestSub/case"}
# command-line-arguments
not json at all
{"Action":"pass","Package":"ex.com/m/a"}
`

func TestCheckGuards(t *testing.T) {
	cfg := mustConfig(t, guardsCfg)
	r, err := CheckGuards(cfg, strings.NewReader(testJSON))
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, f := range r.Findings {
		got[f.Subject] = f.Message
	}
	want := map[string]string{"TestSkip": "skip", "TestGone": "流れていない", "TestFail": "落ちた", "TestOther": "流れていない"}
	if r.Status != StatusFail || len(got) != len(want) {
		t.Fatalf("%+v", r)
	}
	for name, w := range want {
		if !strings.Contains(got[name], w) {
			t.Errorf("%s: %q, want %q を含む", name, got[name], w)
		}
	}
}

func TestCheckGuardsZeroEvents(t *testing.T) {
	cfg := mustConfig(t, guardsCfg)
	r, err := CheckGuards(cfg, strings.NewReader("ok  \tex.com/m/a\t0.1s\n"))
	if err != nil {
		t.Fatal(err)
	}
	if r.Status != StatusFail || len(r.Findings) != len(cfg.Guards) || !strings.Contains(r.Findings[0].Message, "0 件") {
		t.Fatalf("%+v", r)
	}
}

func TestParseTSImports(t *testing.T) {
	src := `import React from "react";
import type { A } from './types';
import {
  b,
  c as d,
} from "../ui/button";
import "./side-effect.css";
export * from './re';
export { x } from "lib/x";
const m = await import('./lazy');
const fs = require("node:fs");
// import nope from "commented";
/* import nope2 from "block";
   require("block2") */
const s = "import fake from 'in-string'";
const t = ` + "`" + `// not a comment ${1}` + "`" + `;
import last from 'last' // tail
`
	var specs []string
	for _, imp := range ParseTSImports([]byte(src)) {
		specs = append(specs, imp.Spec)
	}
	want := []string{"react", "./types", "../ui/button", "./side-effect.css", "./re", "lib/x", "./lazy", "node:fs", "last"}
	if !reflect.DeepEqual(specs, want) {
		t.Fatalf("specs = %q\nwant   %q", specs, want)
	}
	if imps := ParseTSImports([]byte(src)); imps[2].Line != 6 || imps[8].Line != 17 {
		t.Errorf("行の番号（指定の書いてある行）: %+v", imps)
	}
}

func TestTSDenied(t *testing.T) {
	deny := []string{"react", "web/ui/**"}
	cases := []struct {
		file, spec string
		want       bool
	}{
		{"web/domain/a.ts", "react", true},
		{"web/domain/a.ts", "react-dom", false},
		{"web/domain/a.ts", "../ui/button", true},
		{"web/domain/x/a.ts", "../ui/button", false},
		{"web/domain/a.ts", "./ui/button", false},
	}
	for _, c := range cases {
		if got := TSDenied(deny, c.file, c.spec); got != c.want {
			t.Errorf("TSDenied(%q, %q) = %v", c.file, c.spec, got)
		}
	}
}
