package check

import (
	"errors"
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
	write(t, root, "db/ignored.sql", "-- git が無視する\n")
	repoFiles := []string{"db/001.sql", "db/002.sql"}
	res, err := AddPins(root, root, cfg, []string{"db"}, repoFiles)
	if err != nil || len(res) != 2 || res[0].Status != PinAdded {
		t.Fatalf("AddPins = %+v, %v", res, err)
	}
	// 同じ中身なら何度足しても変わらない
	if res, err = AddPins(root, filepath.Join(root, "db"), cfg, []string{"001.sql"}, repoFiles); err != nil || res[0].Status != PinUnchanged {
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
	var conflict *PinConflictError
	if _, err := AddPins(root, root, cfg, []string{"db/001.sql"}, repoFiles); !errors.As(err, &conflict) {
		t.Errorf("書き換えた後の AddPins = %v", err)
	}
	if _, err := AddPins(root, root, cfg, []string{"../x"}, repoFiles); err == nil {
		t.Error("リポジトリの外を固定できた")
	}
}

func TestPinsEdges(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()
	cfg := mustConfig(t, "version: 1\n")
	write(t, root, config.FileName, "version: 1\n")
	write(t, root, "db/001.sql", "a\n")
	write(t, outside, "s.txt", "外\n")
	if err := os.Symlink(outside, filepath.Join(root, "db", "link")); err != nil {
		t.Fatal(err)
	}
	repoFiles := []string{config.FileName, "db/001.sql", "db/link"}

	t.Run("pin . は設定・表・git が無視するファイルを足さない", func(t *testing.T) {
		write(t, root, "node_modules/x/index.js", "x\n")
		res, err := AddPins(root, root, cfg, []string{"."}, []string{config.FileName, "db/001.sql"})
		if err != nil || len(res) != 1 || res[0].Path != "db/001.sql" {
			t.Fatalf("%+v %v", res, err)
		}
		if _, err := AddPins(root, root, cfg, []string{config.FileName}, repoFiles); err == nil {
			t.Error("設定ファイルを固定できた")
		}
		if r, err := CheckPins(root, cfg); err != nil || r.Status != StatusOK {
			t.Fatalf("pin . のあとの check = %+v %v", r, err)
		}
	})
	t.Run("リンクの先のリポジトリの外のファイルは足さない", func(t *testing.T) {
		if _, err := AddPins(root, root, cfg, []string{"db/link/s.txt"}, repoFiles); err == nil || !strings.Contains(err.Error(), "外") {
			t.Fatalf("%v", err)
		}
	})
	t.Run("表のリポジトリの外のパスは設定の誤り", func(t *testing.T) {
		sum := strings.Repeat("0", 64)
		for _, p := range []string{"../out.txt", "/etc/hosts", "a/../b", ".git/config", `a\b`} {
			if _, err := ParsePins([]byte(sum + "  " + p + "\n")); !config.IsConfigError(err) {
				t.Errorf("%s: %v", p, err)
			}
		}
	})
	t.Run("表がリンクなら書かない", func(t *testing.T) {
		pinsFile := filepath.Join(root, ".mamori", "pins.txt")
		target := filepath.Join(outside, "pins.txt")
		write(t, outside, "pins.txt", "")
		saved, _ := os.ReadFile(pinsFile)
		if err := os.Remove(pinsFile); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, pinsFile); err != nil {
			t.Fatal(err)
		}
		if _, err := AddPins(root, root, cfg, []string{"db/001.sql"}, repoFiles); err == nil {
			t.Error("リンクの表に書いた")
		}
		if b, _ := os.ReadFile(target); len(b) != 0 {
			t.Errorf("外のファイルが書き換わった: %q", b)
		}
		if err := os.Remove(pinsFile); err != nil {
			t.Fatal(err)
		}
		write(t, root, ".mamori/pins.txt", string(saved))
	})
	t.Run("ディレクトリに置き換えると落ちる（1）", func(t *testing.T) {
		if err := os.Remove(filepath.Join(root, "db/001.sql")); err != nil {
			t.Fatal(err)
		}
		if err := os.Mkdir(filepath.Join(root, "db/001.sql"), 0o755); err != nil {
			t.Fatal(err)
		}
		r, err := CheckPins(root, cfg)
		if err != nil || r.Status != StatusFail || !strings.Contains(r.Findings[0].Message, "普通のファイルでなくなった") {
			t.Fatalf("%+v %v", r, err)
		}
		if err := os.Remove(filepath.Join(root, "db/001.sql")); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("名前の大文字小文字を変えると落ちる", func(t *testing.T) {
		write(t, root, "db/001.SQL", "a\n")
		r, err := CheckPins(root, cfg)
		if err != nil || r.Status != StatusFail || !strings.Contains(r.Findings[0].Message, "消えた") {
			t.Fatalf("%+v %v", r, err)
		}
	})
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
    package: ex.com/m/a
    reason: r1
  - name: TestSkip
    package: ex.com/m/a
    reason: r2
  - name: TestGone
    package: ex.com/m/a
    reason: r3
  - name: TestFail
    package: ex.com/m/a
    reason: r4
  - name: TestOther
    package: ex.com/m/a
    reason: r5
  - name: TestSub/case
    package: ex.com/m/a
    reason: r6
  - name: TestParent
    package: ex.com/m/a
    reason: r7
  - name: TestTwice
    package: ex.com/m/a
    reason: r8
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
{"Action":"run","Package":"ex.com/m/a","Test":"TestParent"}
{"Action":"run","Package":"ex.com/m/a","Test":"TestParent/締めた年度"}
{"Action":"skip","Package":"ex.com/m/a","Test":"TestParent/締めた年度"}
{"Action":"run","Package":"ex.com/m/a","Test":"TestParent/開いた年度"}
{"Action":"pass","Package":"ex.com/m/a","Test":"TestParent/開いた年度"}
{"Action":"pass","Package":"ex.com/m/a","Test":"TestParent"}
{"Action":"run","Package":"ex.com/m/a","Test":"TestTwice"}
{"Action":"pass","Package":"ex.com/m/a","Test":"TestTwice"}
{"Action":"run","Package":"ex.com/m/a","Test":"TestTwice"}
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
	want := map[string]string{"TestSkip": "skip", "TestGone": "流れていない", "TestFail": "落ちた", "TestOther": "流れていない",
		"TestParent": "サブテストが skip", "TestTwice": "結果の無い実行"}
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
		{"web/domain/a.ts", "../ui/button.js", true},
		{"web/domain/a.ts", "../ui/button/index.js", true},
		{"web/domain/a.ts", "../ui", true},
		{"web/ui.ts", ".", false},
		{"web/ui/x/a.ts", "..", true},
		{"web/domain/a.ts", "@/ui/button", false},
	}
	for _, c := range cases {
		if got := TSDenied(deny, c.file, c.spec); got != c.want {
			t.Errorf("TSDenied(%q, %q) = %v", c.file, c.spec, got)
		}
	}
}
