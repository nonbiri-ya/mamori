package check

import (
	"bufio"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"

	"github.com/nonbiri-ya/mamori/internal/config"
	"github.com/nonbiri-ya/mamori/internal/glob"
)

// CheckDeps は依存の向きの決まりを当てる。files は TS の対象を選ぶためのリポジトリのファイルの一覧。
// from がどれにも当たらない決まりは設定の誤り（綴り違い・移動・改名で決まりが黙って効かなくなるのを止める）。
func CheckDeps(root string, cfg *config.Config, files []string) (*Result, error) {
	r := newResult(Deps)
	var parts []string
	var blocking []string
	if cfg.Deps.Go != nil {
		n, b, err := checkGoDeps(root, cfg, r)
		if err != nil {
			return nil, err
		}
		blocking = append(blocking, b...)
		if n == 0 {
			r.fail(Finding{Path: cfg.GoDir(), Message: "Go のパッケージが 0（deps.go.dir が違う・Go のファイルが無い）"})
		}
		parts = append(parts, fmt.Sprintf("Go のパッケージ %d（決まり %d）", n, len(cfg.Deps.Go.Rules)))
	}
	if cfg.Deps.TS != nil {
		n, compiler, b, err := checkTSDeps(root, cfg, files, r)
		if err != nil {
			return nil, err
		}
		blocking = append(blocking, b...)
		parts = append(parts, fmt.Sprintf("TS のファイル %d（決まり %d%s）", n, len(cfg.Deps.TS.Rules), compiler))
	}
	if len(parts) == 0 {
		r.Status = StatusSkipped
		r.Summary = "deps の決まりが無い"
		return r, nil
	}
	r.Summary = strings.Join(parts, "、") + "を確かめた"
	if len(blocking) > 0 {
		// 見つけた所見は残し、確かめられない所があることを誤り（2）として出す
		r.Status = StatusError
		r.Error = strings.Join(blocking, "; ")
	}
	return r, nil
}

// globHits は、決まりの from の glob ごとに、当たった数を数える。
type globHits struct {
	rules []config.DepsRule
	hits  [][]int
}

func newGlobHits(rules []config.DepsRule) *globHits {
	h := &globHits{rules: rules, hits: make([][]int, len(rules))}
	for i, r := range rules {
		h.hits[i] = make([]int, len(r.From))
	}
	return h
}

// match は、決まり ri の from のどれかが name に当たるかを返し、当たった glob を数える。
func (h *globHits) match(ri int, name string) bool {
	hit := false
	for gi, g := range h.rules[ri].From {
		if glob.Match(g, name) {
			h.hits[ri][gi]++
			hit = true
		}
	}
	return hit
}

// unmatched は、どれにも当たらなかった from の glob を設定の誤りにする（並びの 1 つだけの綴り違いも拾う）。
func (h *globHits) unmatched(where, target string) error {
	var msgs []string
	for ri, gs := range h.hits {
		for gi, n := range gs {
			if n == 0 {
				msgs = append(msgs, fmt.Sprintf("%s.rules[%d].from[%d]: %s が %sのどれにも当たらない", where, ri, gi, h.rules[ri].From[gi], target))
			}
		}
	}
	if len(msgs) > 0 {
		return &config.Error{Msgs: msgs}
	}
	return nil
}

// GoModulePath は go.mod の module の行を読む。
func GoModulePath(root string, cfg *config.Config) (string, error) {
	f, err := os.Open(filepath.Join(root, filepath.FromSlash(cfg.GoDir()), "go.mod"))
	if err != nil {
		return "", err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		if rest, ok := strings.CutPrefix(strings.TrimSpace(sc.Text()), "module"); ok {
			rest, _, _ = strings.Cut(rest, "//")
			if mod := strings.Trim(strings.TrimSpace(rest), `"`); mod != "" {
				return mod, nil
			}
		}
	}
	return "", fmt.Errorf("go.mod に module が無い")
}

// GoImportPathOf は、リポジトリの中の Go のファイルのパッケージの import パスを返す（go.mod の外なら空）。
func GoImportPathOf(root string, cfg *config.Config, file string) (string, error) {
	dir := path.Clean(cfg.GoDir())
	if !pathUnder(file, dir) {
		return "", nil
	}
	mod, err := GoModulePath(root, cfg)
	if err != nil {
		return "", err
	}
	rel := path.Dir(file)
	if dir != "." {
		rel = strings.TrimPrefix(strings.TrimPrefix(rel, dir), "/")
	}
	if rel == "." || rel == "" {
		return mod, nil
	}
	return mod + "/" + rel, nil
}

// pathUnder は、p が dir の下（dir 自身を含む）かを返す。
func pathUnder(p, dir string) bool {
	dir = path.Clean(dir)
	return dir == "." || p == dir || strings.HasPrefix(p, dir+"/")
}

func relTo(root, p string) string {
	rel, err := filepath.Rel(root, p)
	if err != nil {
		return p
	}
	return filepath.ToSlash(rel)
}

func sortedKeys(m map[string]bool) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
