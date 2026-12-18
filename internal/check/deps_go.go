package check

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"go/build/constraint"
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
// deps.go.exclude に当たるファイルと、//go:build ignore だけのファイル（go generate の台本など。ビルドに入らない）は読まない。
func scanGoModule(root, moduleDir, modulePath string, exclude []string, r *Result) ([]*goPkg, error) {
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
		rel := relTo(root, p)
		if glob.MatchAny(exclude, rel) {
			return nil
		}
		if ignored, err := buildIgnored(p); err != nil {
			return err
		} else if ignored {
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
		f := goFile{Rel: rel, Test: strings.HasSuffix(name, "_test.go")}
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

// buildIgnored は、ファイルの //go:build の式がちょうど ignore だけかを返す。
func buildIgnored(file string) (bool, error) {
	f, err := os.Open(file)
	if err != nil {
		return false, err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if strings.HasPrefix(line, "package ") {
			return false, nil
		}
		if constraint.IsGoBuild(line) {
			expr, err := constraint.Parse(line)
			if err != nil {
				return false, nil
			}
			tag, ok := expr.(*constraint.TagExpr)
			return ok && tag.Tag == ignoreBuildTag, nil
		}
	}
	return false, sc.Err()
}

// ignoreBuildTag は、ビルドに入れないファイルに付ける慣わしのタグ。
const ignoreBuildTag = "ignore"

// listedPackage は go list -json の 1 パッケージのうち使う所。
type listedPackage struct {
	ImportPath string
	Deps       []string
	Error      *struct{ Err string }
}

// externalDeps は、主のモジュールの外のパッケージ（標準・ほかのモジュール）の間接の依存を go list で読む。
// その機械で読めないパッケージ（ビルドの条件で外れる syscall/js など）は、誤りの文を unreadable に返す。
func externalDeps(moduleDir string, pkgs []string) (deps map[string][]string, unreadable map[string]string, err error) {
	deps, unreadable = map[string][]string{}, map[string]string{}
	if len(pkgs) == 0 {
		return deps, unreadable, nil
	}
	cmd := exec.Command("go", append([]string{"list", "-e", "-deps", "-json", "--"}, pkgs...)...)
	cmd.Dir = moduleDir
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, nil, fmt.Errorf("go list（%s）: %v: %s", moduleDir, err, strings.TrimSpace(stderr.String()))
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
			return nil, nil, fmt.Errorf("go list の出力を読めない: %w", err)
		}
		if want[p.ImportPath] && p.Error != nil {
			unreadable[p.ImportPath] = firstLine(p.Error.Err)
		}
		deps[p.ImportPath] = p.Deps
	}
	return deps, unreadable, nil
}

func firstLine(s string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(s), "\n")
	return line
}

// checkGoDeps は Go の決まりを当て、パッケージの数を返す。
// blocking は、間接の決まりのあるパッケージから辿れるのに go list で読めない外のパッケージ（確かめられないので 2）。
// 決まりと関わらない所の読めないパッケージは注意に出す。
func checkGoDeps(root string, cfg *config.Config, r *Result) (n int, blocking []string, err error) {
	gd := cfg.Deps.Go
	moduleDir := filepath.Join(root, filepath.FromSlash(cfg.GoDir()))
	mod, err := GoModulePath(root, cfg)
	if err != nil {
		return 0, nil, err
	}
	pkgs, err := scanGoModule(root, moduleDir, mod, gd.Exclude, r)
	if err != nil {
		return 0, nil, err
	}
	if len(pkgs) == 0 {
		// パッケージが 0 なら、決まりの当たり外れより先に落とす（CheckDeps が理由を出す）
		return 0, nil, nil
	}
	inModule := map[string]*goPkg{}
	for _, p := range pkgs {
		inModule[p.ImportPath] = p
	}

	var ext map[string][]string
	var unreadable map[string]string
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
		if ext, unreadable, err = externalDeps(moduleDir, sortedKeys(set)); err != nil {
			return 0, nil, err
		}
	}

	matched := newGlobHits(gd.Rules)
	// blocked は、間接の決まりのあるパッケージから辿れる読めない外のパッケージ → 辿ったパッケージ
	blocked := map[string]map[string]bool{}
	for _, p := range pkgs {
		direct := p.imports(gd.Tests)
		for ri, rule := range gd.Rules {
			if !matched.match(ri, p.ImportPath) {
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
				if _, ok := unreadable[dep]; ok {
					if blocked[dep] == nil {
						blocked[dep] = map[string]bool{}
					}
					blocked[dep][p.ImportPath] = true
				}
				if !hits[dep] && dep != p.ImportPath && glob.MatchAny(rule.Deny, dep) {
					r.fail(Finding{Path: p.Dir, Subject: dep,
						Message: fmt.Sprintf("%s が %s を間接に使っている", p.ImportPath, dep), Reason: rule.Reason})
				}
			}
		}
	}
	if err := matched.unmatched("deps.go", "Go のパッケージ"); err != nil {
		return 0, nil, err
	}
	unreadableNames := make([]string, 0, len(unreadable))
	for ip := range unreadable {
		unreadableNames = append(unreadableNames, ip)
	}
	sort.Strings(unreadableNames)
	for _, ip := range unreadableNames {
		if froms, ok := blocked[ip]; ok {
			blocking = append(blocking, fmt.Sprintf("%s（%s から辿る）を go list で読めないので、間接の決まりを確かめられない: %s", ip, strings.Join(sortedKeys(froms), "・"), unreadable[ip]))
		} else {
			r.note("%s を go list で読めないので、その先の依存は確かめていない（間接の決まりのあるパッケージからは辿らない）: %s", ip, unreadable[ip])
		}
	}
	return len(pkgs), blocking, nil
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
