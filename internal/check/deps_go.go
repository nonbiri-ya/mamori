package check

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"go/parser"
	"go/token"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/nonbiri-ya/mamori/internal/config"
	"github.com/nonbiri-ya/mamori/internal/glob"
)

// cgoPseudoImport は cgo の import "C"。パッケージではないので go list に渡さない。
const cgoPseudoImport = "C"

// goFile は Go のファイルの 1 つ。
type goFile struct {
	Rel     string // リポジトリの根からの相対
	Test    bool
	Imports []string
}

// goPkg は主のモジュールの 1 パッケージ（ディレクトリ）。
type goPkg struct {
	ImportPath string
	Dir        string // リポジトリの根からの相対
	Files      []goFile
}

// imports は、パッケージの直の import を返す（withTests なら試験のファイルも）。
func (p *goPkg) imports(withTests bool) []string {
	set := map[string]bool{}
	for _, f := range p.Files {
		if f.Test && !withTests {
			continue
		}
		for _, i := range f.Imports {
			set[i] = true
		}
	}
	return sortedKeys(set)
}

// scanGoModule は、モジュールの下の .go のファイルを、ビルドの条件（タグ・OS・cgo）に関係なく全部 go/parser で読む。
// 機械・GOFLAGS・CGO_ENABLED で結果が変わらないようにするため、go list の GoFiles は使わない。
// go のツールと同じく、. と _ で始まる名前・testdata・vendor と、go.mod のある下のディレクトリ（別のモジュール）は見ない。
func scanGoModule(root, moduleDir, modulePath string, r *Result) ([]*goPkg, error) {
	byDir := map[string]*goPkg{}
	err := filepath.WalkDir(moduleDir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		name := d.Name()
		if d.IsDir() {
			if p == moduleDir {
				return nil
			}
			if strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_") || name == "testdata" || name == "vendor" {
				return filepath.SkipDir
			}
			if _, err := os.Stat(filepath.Join(p, "go.mod")); err == nil {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(name, ".go") || strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_") || !d.Type().IsRegular() {
			return nil
		}
		dir := filepath.Dir(p)
		pkg := byDir[dir]
		if pkg == nil {
			relDir, err := filepath.Rel(moduleDir, dir)
			if err != nil {
				return err
			}
			ip := modulePath
			if relDir != "." {
				ip += "/" + filepath.ToSlash(relDir)
			}
			pkg = &goPkg{ImportPath: ip, Dir: relTo(root, dir)}
			byDir[dir] = pkg
		}
		f := goFile{Rel: relTo(root, p), Test: strings.HasSuffix(name, "_test.go")}
		parsed, perr := parser.ParseFile(token.NewFileSet(), p, nil, parser.ImportsOnly)
		if perr != nil {
			// 読めないファイルは import が欠けるので、黙って通さない
			r.fail(Finding{Path: f.Rel, Subject: pkg.ImportPath, Message: "Go のファイルを読めない: " + perr.Error()})
		}
		if parsed != nil {
			for _, s := range parsed.Imports {
				if v, err := strconv.Unquote(s.Path.Value); err == nil {
					f.Imports = append(f.Imports, v)
				}
			}
		}
		pkg.Files = append(pkg.Files, f)
		return nil
	})
	if err != nil {
		return nil, err
	}
	pkgs := make([]*goPkg, 0, len(byDir))
	for _, p := range byDir {
		pkgs = append(pkgs, p)
	}
	sort.Slice(pkgs, func(i, j int) bool { return pkgs[i].ImportPath < pkgs[j].ImportPath })
	return pkgs, nil
}

// listedPackage は go list -json の 1 パッケージのうち使う所。
type listedPackage struct {
	ImportPath string
	Deps       []string
	Error      *struct{ Err string }
}

// externalDeps は、主のモジュールの外のパッケージ（標準・ほかのモジュール）の間接の依存を go list で読む。
func externalDeps(moduleDir string, pkgs []string) (map[string][]string, error) {
	deps := map[string][]string{}
	if len(pkgs) == 0 {
		return deps, nil
	}
	cmd := exec.Command("go", append([]string{"list", "-e", "-deps", "-json", "--"}, pkgs...)...)
	cmd.Dir = moduleDir
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("go list（%s）: %v: %s", moduleDir, err, strings.TrimSpace(stderr.String()))
	}
	want := map[string]bool{}
	for _, p := range pkgs {
		want[p] = true
	}
	dec := json.NewDecoder(bytes.NewReader(out))
	for {
		var p listedPackage
		if err := dec.Decode(&p); errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			return nil, fmt.Errorf("go list の出力を読めない: %w", err)
		}
		if want[p.ImportPath] && p.Error != nil {
			return nil, fmt.Errorf("go list で %s を読めない（間接の依存が分からない）: %s", p.ImportPath, p.Error.Err)
		}
		deps[p.ImportPath] = p.Deps
	}
	return deps, nil
}

// checkGoDeps は Go の決まりを当て、パッケージの数を返す。
func checkGoDeps(root string, cfg *config.Config, r *Result) (int, error) {
	gd := cfg.Deps.Go
	moduleDir := filepath.Join(root, filepath.FromSlash(cfg.GoDir()))
	mod, err := GoModulePath(root, cfg)
	if err != nil {
		return 0, err
	}
	pkgs, err := scanGoModule(root, moduleDir, mod, r)
	if err != nil {
		return 0, err
	}
	if len(pkgs) == 0 {
		// パッケージが 0 なら、決まりの当たり外れより先に落とす（CheckDeps が理由を出す）
		return 0, nil
	}
	inModule := map[string]*goPkg{}
	for _, p := range pkgs {
		inModule[p.ImportPath] = p
	}

	var ext map[string][]string
	needTransitive := false
	for _, rule := range gd.Rules {
		needTransitive = needTransitive || rule.Transitive
	}
	if needTransitive {
		set := map[string]bool{}
		for _, p := range pkgs {
			for _, i := range p.imports(true) {
				if inModule[i] == nil && i != cgoPseudoImport {
					set[i] = true
				}
			}
		}
		if ext, err = externalDeps(moduleDir, sortedKeys(set)); err != nil {
			return 0, err
		}
	}

	matched := make([]int, len(gd.Rules))
	for _, p := range pkgs {
		direct := p.imports(gd.Tests)
		for ri, rule := range gd.Rules {
			if !glob.MatchAny(rule.From, p.ImportPath) {
				continue
			}
			matched[ri]++
			hits := map[string]bool{}
			for _, imp := range direct {
				if imp != p.ImportPath && glob.MatchAny(rule.Deny, imp) {
					hits[imp] = true
				}
			}
			// 直に使うものは、使っているファイルを示す
			for _, imp := range sortedKeys(hits) {
				for _, f := range p.Files {
					if f.Test && !gd.Tests {
						continue
					}
					for _, i := range f.Imports {
						if i == imp {
							r.fail(Finding{Path: f.Rel, Subject: imp,
								Message: fmt.Sprintf("%s が %s を import している", p.ImportPath, imp), Reason: rule.Reason})
						}
					}
				}
			}
			if !rule.Transitive {
				continue
			}
			for _, dep := range transitiveDeps(direct, inModule, ext) {
				if !hits[dep] && dep != p.ImportPath && glob.MatchAny(rule.Deny, dep) {
					r.fail(Finding{Path: p.Dir, Subject: dep,
						Message: fmt.Sprintf("%s が %s を間接に使っている", p.ImportPath, dep), Reason: rule.Reason})
				}
			}
		}
	}
	if err := unmatchedRules("deps.go", gd.Rules, matched, " Go のパッケージ"); err != nil {
		return 0, err
	}
	return len(pkgs), nil
}

// transitiveDeps は、直の import から辿れるパッケージを全部返す。主のモジュールの中は自前で読んだ import（試験のファイルを除く）を、
// 外は go list の Deps を辿る。
func transitiveDeps(direct []string, inModule map[string]*goPkg, ext map[string][]string) []string {
	seen := map[string]bool{}
	queue := append([]string(nil), direct...)
	for len(queue) > 0 {
		ip := queue[0]
		queue = queue[1:]
		if seen[ip] {
			continue
		}
		seen[ip] = true
		if p := inModule[ip]; p != nil {
			queue = append(queue, p.imports(false)...)
			continue
		}
		for _, d := range ext[ip] {
			seen[d] = true
		}
	}
	return sortedKeys(seen)
}
