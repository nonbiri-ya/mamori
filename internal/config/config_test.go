package config

import (
	"strings"
	"testing"
)

const valid = `
version: 1
components:
  - name: engine
    paths: ["app/engine/**"]
    design: ["docs/design.md#engine"]
  - name: store
    paths: ["app/store/**"]
owners:
  generated: ["**/*.gen.go"]
  exclude: ["README.md"]
deps:
  go:
    dir: app
    rules:
      - from: ["ex.com/app/engine/**"]
        deny: ["database/sql"]
        reason: エンジンは I/O を持たない
  ts:
    rules:
      - from: ["web/domain/**"]
        deny: ["react"]
        reason: 画面の道具を使わない
guards:
  - name: TestClosedYear
    package: ex.com/app/engine
    reason: 締めた年度は変えない
    component: engine
`

func TestParseValid(t *testing.T) {
	c, err := Parse([]byte(valid))
	if err != nil {
		t.Fatal(err)
	}
	if c.GoDir() != "app" || c.PinsPath() != DefaultPinsFile || len(c.Components) != 2 || c.Component("store") == nil {
		t.Fatalf("読んだ中身が違う: %+v", c)
	}
}

func TestParseErrors(t *testing.T) {
	cases := map[string]struct{ yaml, want string }{
		"版":        {"version: 2\n", "version"},
		"知らない項目":   {"version: 1\nunknown: 1\n", "unknown"},
		"理由が無い":    {"version: 1\ndeps:\n  go:\n    rules:\n      - from: [a]\n        deny: [b]\n", "reason"},
		"部品が無い":    {"version: 1\nguards:\n  - name: T\n    reason: r\n    component: x\n", "components に無い"},
		"名前の重なり":   {"version: 1\ncomponents:\n  - name: a\n    paths: [x]\n  - name: a\n    paths: [y]\n", "重なっている"},
		"glob の誤り": {"version: 1\ncomponents:\n  - name: a\n    paths: [\"x/**.go\"]\n", "**"},
		"根の外":      {"version: 1\npins:\n  file: ../p.txt\n", "相対パス"},
		"空":        {"", "空"},
		"TS の間接":   {"version: 1\ndeps:\n  ts:\n    rules:\n      - from: [a]\n        deny: [b]\n        reason: r\n        transitive: true\n", "transitive"},
	}
	for name, c := range cases {
		_, err := Parse([]byte(c.yaml))
		if err == nil || !IsConfigError(err) || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: err = %v, want 設定の誤り（%q を含む）", name, err, c.want)
		}
	}
}

// YAML 1.2 では yes・no・on・off は文字列（1.1 の真偽値ではない）
func TestYAML12Strings(t *testing.T) {
	c, err := Parse([]byte("version: 1\ncomponents:\n  - name: no\n    paths: [on]\n"))
	if err != nil {
		t.Fatal(err)
	}
	if c.Components[0].Name != "no" || c.Components[0].Paths[0] != "on" {
		t.Fatalf("%+v", c.Components[0])
	}
}
