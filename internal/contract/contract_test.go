package contract

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nonbiri-ya/mamori/internal/config"
)

const cfgYAML = `version: 1
components:
  - name: engine
    description: 計算
    paths: ["app/engine/**"]
    design: ["docs/d.md#a"]
  - name: ui
    paths: ["web/ui/**"]
owners:
  exclude: ["README.md"]
deps:
  go:
    dir: app
    rules:
      - from: ["ex.com/app/engine/**"]
        deny: ["database/sql"]
        reason: I/O を持たない
        transitive: true
      - from: ["ex.com/app/**"]
        deny: ["ex.com/app/engine"]
        reason: 下から使わない
  ts:
    rules:
      - from: ["web/domain/**"]
        deny: ["web/ui/**"]
        reason: 画面を知らない
guards:
  - name: TestByComponent
    package: ex.com/app/other
    reason: c
    component: engine
  - name: TestByPackage
    package: ex.com/app/engine
    reason: p
  - name: TestOther
    package: ex.com/app/other
    reason: o
`

func setup(t *testing.T) (string, *config.Config) {
	t.Helper()
	root := t.TempDir()
	for rel, c := range map[string]string{"app/go.mod": "module ex.com/app\n", ".mamori/pins.txt": strings.Repeat("a", 64) + "  app/engine/fixed.sql\n"} {
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(c), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	cfg, err := config.Parse([]byte(cfgYAML))
	if err != nil {
		t.Fatal(err)
	}
	return root, cfg
}

func TestForGo(t *testing.T) {
	root, cfg := setup(t)
	c, err := For(root, cfg, "app/engine/engine.go")
	if err != nil {
		t.Fatal(err)
	}
	if c.GoPackage != "ex.com/app/engine" || len(c.Components) != 1 || c.Description != "計算" || c.Design[0] != "docs/d.md#a" || c.Pinned {
		t.Fatalf("%+v", c)
	}
	var dirs []string
	for _, r := range c.Rules {
		dirs = append(dirs, r.Direction+" "+r.Reason)
	}
	want := []string{Outgoing + " I/O を持たない", Outgoing + " 下から使わない", Incoming + " 下から使わない"}
	if strings.Join(dirs, ",") != strings.Join(want, ",") {
		t.Errorf("決まり: %v", dirs)
	}
	if len(c.Guards) != 2 || c.Guards[0].Name != "TestByComponent" || c.Guards[1].Name != "TestByPackage" {
		t.Errorf("守りの試験: %+v", c.Guards)
	}
	text := c.Text()
	for _, w := range []string{"使ってはいけない（間接も）: database/sql — I/O を持たない", "これを使ってはいけない所: ex.com/app/** — 下から使わない", "TestByPackage — p"} {
		if !strings.Contains(text, w) {
			t.Errorf("%q が無い:\n%s", w, text)
		}
	}
}

func TestForOthers(t *testing.T) {
	root, cfg := setup(t)
	cases := []struct {
		file string
		want []string
	}{
		{"app/engine/fixed.sql", []string{"固定したファイル"}},
		{"web/ui/button.tsx", []string{"部品: ui", "これを使ってはいけない所: web/domain/** — 画面を知らない"}},
		{"web/domain/a.ts", []string{"どの部品にも属さない", "使ってはいけない: web/ui/**"}},
		{"README.md", []string{"持ち主の検査の対象外"}},
		{"app/engine/new.go", []string{"部品: engine"}},
	}
	for _, c := range cases {
		got, err := For(root, cfg, c.file)
		if err != nil {
			t.Fatal(err)
		}
		text := got.Text()
		for _, w := range c.want {
			if !strings.Contains(text, w) {
				t.Errorf("%s: %q が無い:\n%s", c.file, w, text)
			}
		}
	}
}
