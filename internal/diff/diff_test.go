package diff

import (
	"strings"
	"testing"

	"github.com/nonbiri-ya/mamori/internal/check"
	"github.com/nonbiri-ya/mamori/internal/config"
)

func parse(t *testing.T, y string) *config.Config {
	t.Helper()
	c, err := config.Parse([]byte(y))
	if err != nil {
		t.Fatal(err)
	}
	return c
}

const baseCfg = `version: 1
components:
  - name: a
    paths: ["a/**"]
deps:
  go:
    dir: app
    rules:
      - from: ["m/a/**"]
        deny: ["net/http"]
        reason: r
        transitive: true
guards:
  - name: TestA
    package: m/a
    reason: g
`

func TestCompare(t *testing.T) {
	sum := strings.Repeat("a", 64)
	base := Side{Config: parse(t, baseCfg), Pins: []check.Pin{{Path: "db/1.sql", SHA256: sum}, {Path: "db/2.sql", SHA256: sum}}}
	headCfg := strings.NewReplacer(
		"        transitive: true\n", "",
		"    package: m/a\n", "    package: m/**\n",
		"    dir: app\n", "    dir: app\n    tests: true\n",
	).Replace(baseCfg) + "owners:\n  exclude: [\"**\"]\n"
	head := Side{Config: parse(t, headCfg), Pins: []check.Pin{{Path: "db/1.sql", SHA256: strings.Repeat("b", 64)}, {Path: "db/3.sql", SHA256: sum}}}

	got := map[string]string{}
	for _, c := range Compare(base, head) {
		got[c.Table+" "+c.Kind+" "+c.Key] = c.Before + " → " + c.After
	}
	want := []string{
		"pins changed db/1.sql", "pins removed db/2.sql", "pins added db/3.sql",
		"guards removed m/a TestA", "guards added m/** TestA",
		"deps.go changed m/a/** → 使わない net/http",
		"settings changed deps.go.tests",
		"owners.exclude added **",
	}
	for _, w := range want {
		if _, ok := got[w]; !ok {
			t.Errorf("%q が無い: %v", w, got)
		}
	}
	if len(got) != len(want) {
		t.Errorf("数が違う: %v", got)
	}
	changes := Compare(base, head)
	// 8 件のうち、足した固定・足した守りの試験・試験のファイルを見始める（tests を true に）の 3 件は緩めない。ほかの 5 件（対象外を足したのを含む）は緩めうる
	if n := Loosening(changes); n != 5 {
		t.Errorf("Loosening = %d", n)
	}
	md := Markdown("develop", changes, Loosening(changes))
	for _, w := range []string{"守りを緩めうる変更が 5 件", "| 検査の範囲の設定 | 変えた | `deps.go.tests` | false | true |", "| 持ち主の対象外（除外） | 足した | `**`"} {
		if !strings.Contains(md, w) {
			t.Errorf("Markdown に %q が無い:\n%s", w, md)
		}
	}
}

func TestCompareSettings(t *testing.T) {
	empty := Side{Config: &config.Config{Version: 1}}
	headCfg := strings.Replace(baseCfg, "    dir: app\n", "    dir: app\n    exclude: [\"gen/**\"]\n", 1) + "pins:\n  file: other/pins.txt\n"
	head := Side{Config: parse(t, headCfg)}
	got := map[string]string{}
	for _, c := range Compare(empty, head) {
		if c.Table == TableSettings {
			got[c.Key] = c.Before + " → " + c.After
		}
	}
	want := map[string]string{"deps.go": "なし → あり", "deps.go.dir": "（節が無い） → app", "deps.go.tests": "（節が無い） → false", "deps.go.exclude": "（節が無い） → gen/**",
		"deps.ts.exclude": "なし → なし", "pins.file": ".mamori/pins.txt → other/pins.txt"}
	for k, w := range want {
		if w == "なし → なし" {
			if _, ok := got[k]; ok {
				t.Errorf("%s: 変わっていないのに出た", k)
			}
			continue
		}
		if got[k] != w {
			t.Errorf("%s: %q, want %q", k, got[k], w)
		}
	}
	// 節を足すのは緩めない。pins.file の付け替えは緩めうる
	if n := Loosening(Compare(empty, head)); n != 1 {
		t.Errorf("Loosening = %d", n)
	}
	for _, c := range []struct {
		key, before, after string
		want               bool
	}{
		{"deps.go", "あり", "なし", true}, {"deps.go", "なし", "あり", false},
		{"deps.go.tests", "true", "false", true}, {"deps.go.tests", "false", "true", false},
		{"deps.go.exclude", "なし", "gen/**", true}, {"deps.ts.exclude", "a/**", "なし", true},
	} {
		if got := settingLoosens(Change{Table: TableSettings, Kind: Changed, Key: c.key, Before: c.before, After: c.after}); got != c.want {
			t.Errorf("%s %s→%s: %v", c.key, c.before, c.after, got)
		}
	}
	if md := Markdown("x", nil, 0); !strings.Contains(md, "変更なし") {
		t.Errorf("%s", md)
	}
	if strings.Contains(Markdown("x", []Change{{Table: TablePins, Kind: Added, Key: "a|b"}}, 0), "a|b") {
		t.Error("表の区切りを逃がしていない")
	}
}
