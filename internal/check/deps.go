package check

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"go/parser"
	"go/token"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/nonbiri-ya/mamori/internal/config"
	"github.com/nonbiri-ya/mamori/internal/glob"
)

// goPackage は go list -json の 1 パッケージのうち使う所。
type goPackage struct {
	Dir          string
	ImportPath   string
	Standard     bool
	GoFiles      []string
	CgoFiles     []string
	TestGoFiles  []string
	XTestGoFiles []string
	Imports      []string
	TestImports  []string
	XTestImports []string
	Deps         []string
	Module       *struct{ Main bool }
	Error        *struct{ Err string }
}

// listGoPackages は go list -deps -json ./... を流し、主のモジュールのパッケージだけを返す。
func listGoPackages(moduleDir string) ([]goPackage, error) {
	cmd := exec.Command("go", "list", "-e", "-deps", "-json", "./...")
	cmd.Dir = moduleDir
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("go list（%s）: %v: %s", moduleDir, err, strings.TrimSpace(stderr.String()))
	}
	var pkgs []goPackage
	dec := json.NewDecoder(bytes.NewReader(out))
	for {
		var p goPackage
		if err := dec.Decode(&p); errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			return nil, fmt.Errorf("go list の出力を読めない: %w", err)
		}
		if p.Standard || p.Module == nil || !p.Module.Main {
			continue
		}
		pkgs = append(pkgs, p)
	}
	return pkgs, nil
}

// fileImports は Go のファイルの import パスを読む。
func fileImports(file string) ([]string, error) {
	f, err := parser.ParseFile(token.NewFileSet(), file, nil, parser.ImportsOnly)
	if err != nil {
		return nil, err
	}
	var imps []string
	for _, s := range f.Imports {
		v, err := strconv.Unquote(s.Path.Value)
		if err == nil {
			imps = append(imps, v)
		}
	}
	return imps, nil
}

// checkGoDeps は Go の決まりを当てる。
func checkGoDeps(root string, cfg *config.Config, r *Result) (int, error) {
	gd := cfg.Deps.Go
	moduleDir := filepath.Join(root, filepath.FromSlash(cfg.GoDir()))
	pkgs, err := listGoPackages(moduleDir)
	if err != nil {
		return 0, err
	}
	for _, p := range pkgs {
		// 読めないパッケージは import が欠けるので、黙って通さない（ビルドの条件で全部外れたものは除く）
		if p.Error != nil && !strings.Contains(p.Error.Err, "build constraints exclude all Go files") {
			r.fail(Finding{Path: relTo(root, p.Dir), Subject: p.ImportPath, Message: "パッケージを読めない: " + p.Error.Err})
			continue
		}
		files := append(append([]string{}, p.GoFiles...), p.CgoFiles...)
		direct := append([]string{}, p.Imports...)
		if gd.Tests {
			files = append(append(files, p.TestGoFiles...), p.XTestGoFiles...)
			direct = append(append(direct, p.TestImports...), p.XTestImports...)
		}
		for _, rule := range gd.Rules {
			if !glob.MatchAny(rule.From, p.ImportPath) {
				continue
			}
			hits := map[string]bool{}
			for _, imp := range direct {
				if imp != p.ImportPath && glob.MatchAny(rule.Deny, imp) {
					hits[imp] = true
				}
			}
			// 直に使うものは、使っているファイルを示す
			for _, imp := range sortedKeys(hits) {
				for _, f := range files {
					imps, err := fileImports(filepath.Join(p.Dir, f))
					if err != nil {
						return 0, err
					}
					for _, i := range imps {
						if i == imp {
							r.fail(Finding{Path: relTo(root, filepath.Join(p.Dir, f)), Subject: imp,
								Message: fmt.Sprintf("%s が %s を import している", p.ImportPath, imp), Reason: rule.Reason})
						}
					}
				}
			}
			if !rule.Transitive {
				continue
			}
			for _, dep := range p.Deps {
				if !hits[dep] && dep != p.ImportPath && glob.MatchAny(rule.Deny, dep) {
					r.fail(Finding{Path: relTo(root, p.Dir), Subject: dep,
						Message: fmt.Sprintf("%s が %s を間接に使っている", p.ImportPath, dep), Reason: rule.Reason})
				}
			}
		}
	}
	return len(pkgs), nil
}

// TS・JS の拡張子。
var tsExts = map[string]bool{".ts": true, ".tsx": true, ".mts": true, ".cts": true, ".js": true, ".jsx": true, ".mjs": true, ".cjs": true}

// IsTSFile は TS の import を読む対象のファイルかを返す。
func IsTSFile(p string) bool {
	return tsExts[path.Ext(p)] && !strings.HasSuffix(p, ".d.ts")
}

var tsImportRes = []*regexp.Regexp{
	regexp.MustCompile(`\bimport\s+(?:type\s+)?(?:[\w$*{}\s,]+?\s+from\s+)?["']([^"'\n]+)["']`),
	regexp.MustCompile(`\bexport\s+(?:type\s+)?(?:\*(?:\s+as\s+[\w$]+)?|\{[^}]*\})\s*from\s*["']([^"'\n]+)["']`),
	regexp.MustCompile(`\bimport\s*\(\s*["']([^"'\n]+)["']\s*\)`),
	regexp.MustCompile(`\brequire\s*\(\s*["']([^"'\n]+)["']\s*\)`),
}

// TSImport は TS のファイルの 1 つの import。
type TSImport struct {
	Spec string
	Line int
}

// ParseTSImports は TS・JS の中身から import の指定を読む（コメントの中は読まない）。
// 文字列で組み立てた指定・正規表現の字句の中の引用符は扱わない（決定的な字句の読みだけ）。
func ParseTSImports(src []byte) []TSImport {
	code, strs := stripComments(src)
	inString := func(off int) bool {
		for _, s := range strs {
			if off > s[0] && off < s[1] {
				return true
			}
		}
		return false
	}
	type hit struct {
		off  int
		spec string
	}
	var hits []hit
	seen := map[int]bool{}
	for _, re := range tsImportRes {
		for _, m := range re.FindAllSubmatchIndex(code, -1) {
			if seen[m[2]] || inString(m[0]) {
				continue
			}
			seen[m[2]] = true
			hits = append(hits, hit{m[2], string(code[m[2]:m[3]])})
		}
	}
	sort.Slice(hits, func(i, j int) bool { return hits[i].off < hits[j].off })
	imps := make([]TSImport, 0, len(hits))
	for _, h := range hits {
		imps = append(imps, TSImport{Spec: h.spec, Line: 1 + bytes.Count(code[:h.off], []byte("\n"))})
	}
	return imps
}

// stripComments はコメントを空白に置き換え（改行は残す）、文字列・テンプレートの字句の範囲 [開き, 閉じ] を返す。
func stripComments(src []byte) ([]byte, [][2]int) {
	out := append([]byte(nil), src...)
	var strs [][2]int
	for i := 0; i < len(out); i++ {
		switch c := out[i]; {
		case c == '"' || c == '\'' || c == '`':
			start := i
			for i++; i < len(out) && out[i] != c; i++ {
				if out[i] == '\\' {
					i++
				} else if out[i] == '\n' && c != '`' {
					break
				}
			}
			strs = append(strs, [2]int{start, i})
		case c == '/' && i+1 < len(out) && out[i+1] == '/':
			for ; i < len(out) && out[i] != '\n'; i++ {
				out[i] = ' '
			}
		case c == '/' && i+1 < len(out) && out[i+1] == '*':
			end := bytes.Index(out[i+2:], []byte("*/"))
			stop := len(out)
			if end >= 0 {
				stop = i + 2 + end + 2
			}
			for ; i < stop; i++ {
				if out[i] != '\n' {
					out[i] = ' '
				}
			}
			i--
		}
	}
	return out, strs
}

// TSDenied は、file の import の指定 spec が deny に当たるかを返す。相対の指定はリポジトリの中のパスに解いても当てる。
func TSDenied(deny []string, file, spec string) bool {
	if glob.MatchAny(deny, spec) {
		return true
	}
	if strings.HasPrefix(spec, "./") || strings.HasPrefix(spec, "../") {
		return glob.MatchAny(deny, path.Join(path.Dir(file), spec))
	}
	return false
}

// checkTSDeps は TS の決まりを当てる。
func checkTSDeps(root string, cfg *config.Config, files []string, r *Result) (int, error) {
	n := 0
	for _, f := range files {
		if !IsTSFile(f) {
			continue
		}
		var rules []config.DepsRule
		for _, rule := range cfg.Deps.TS.Rules {
			if glob.MatchAny(rule.From, f) {
				rules = append(rules, rule)
			}
		}
		if len(rules) == 0 {
			continue
		}
		n++
		src, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(f)))
		if err != nil {
			return 0, err
		}
		for _, imp := range ParseTSImports(src) {
			for _, rule := range rules {
				if TSDenied(rule.Deny, f, imp.Spec) {
					r.fail(Finding{Path: fmt.Sprintf("%s:%d", f, imp.Line), Subject: imp.Spec,
						Message: fmt.Sprintf("%s を import している", imp.Spec), Reason: rule.Reason})
				}
			}
		}
	}
	return n, nil
}

// CheckDeps は依存の向きの決まりを当てる。files は TS の対象を選ぶためのリポジトリのファイルの一覧。
func CheckDeps(root string, cfg *config.Config, files []string) (*Result, error) {
	r := newResult(Deps)
	var parts []string
	if cfg.Deps.Go != nil {
		n, err := checkGoDeps(root, cfg, r)
		if err != nil {
			return nil, err
		}
		parts = append(parts, fmt.Sprintf("Go のパッケージ %d（決まり %d）", n, len(cfg.Deps.Go.Rules)))
	}
	if cfg.Deps.TS != nil {
		n, err := checkTSDeps(root, cfg, files, r)
		if err != nil {
			return nil, err
		}
		parts = append(parts, fmt.Sprintf("TS のファイル %d（決まり %d）", n, len(cfg.Deps.TS.Rules)))
	}
	if len(parts) == 0 {
		r.Status = StatusSkipped
		r.Summary = "deps の決まりが無い"
		return r, nil
	}
	r.Summary = strings.Join(parts, "、") + "を確かめた"
	return r, nil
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
