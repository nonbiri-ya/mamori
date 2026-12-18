package check

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/nonbiri-ya/mamori/internal/config"
	"github.com/nonbiri-ya/mamori/internal/glob"
)

// tsImportsScript は、対象のリポジトリの TypeScript のコンパイラで import を取る node の台本。
//
//go:embed ts_imports.js
var tsImportsScript string

// TS・JS の拡張子。
var tsExts = map[string]bool{".ts": true, ".tsx": true, ".mts": true, ".cts": true, ".js": true, ".jsx": true, ".mjs": true, ".cjs": true}

// IsTSFile は TS の import を読む対象のファイルかを返す（型の宣言のファイルは除く）。
func IsTSFile(p string) bool {
	return tsExts[path.Ext(p)] && !strings.HasSuffix(p, ".d.ts") && !strings.HasSuffix(p, ".d.mts") && !strings.HasSuffix(p, ".d.cts")
}

// TSImport は TS のファイルの 1 つの import。
type TSImport struct {
	Spec string `json:"spec"`
	Line int    `json:"line"`
}

type tsUnreadable struct {
	Line int `json:"line"`
	// Kind は tsUnreadableSyntax（構文の誤り）か tsUnreadableComputed（式で組み立てた指定）。
	Kind   string `json:"kind"`
	Reason string `json:"reason"`
}

// 読めなかったわけ（ts_imports.js の kind と同じ値）。
const (
	tsUnreadableSyntax   = "syntax"
	tsUnreadableComputed = "computed"
)

type tsParsed struct {
	Rel        string         `json:"rel"`
	Imports    []TSImport     `json:"imports"`
	Unreadable []tsUnreadable `json:"unreadable"`
}

// TSInputError は TS の import を読めないこと（終了の番号 2）。読めないものを黙って通さない。
type TSInputError struct{ Msgs []string }

func (e *TSInputError) Error() string {
	return "TS の import を読めない: " + strings.Join(e.Msgs, "; ")
}

// 対応する TypeScript の版（MinMajor.MinMinor 以上、MaxMajor 未満）。7 は createSourceFile を持つ入口が無い。
const (
	tsMinMajor = 3
	tsMinMinor = 9
	tsMaxMajor = 7
)

// TSSupportedVersions は対応する版の範囲の文言。
var TSSupportedVersions = fmt.Sprintf("%d.%d 以上 %d 未満", tsMinMajor, tsMinMinor, tsMaxMajor)

// tsTimeout は node で import を読む時間の上限。
var tsTimeout = 2 * time.Minute

// tsCompiler は使う TypeScript のコンパイラ。
type tsCompiler struct {
	Dir     string
	Version string
}

// findTypeScript は、設定のある根の node_modules/typescript だけを使う（下の階層の node_modules は使わない。
// 下に置いた別物のコンパイラで結果を変えさせない）。版が対応の外なら TSInputError。
func findTypeScript(root string) (*tsCompiler, error) {
	dir := filepath.Join(root, "node_modules", "typescript")
	b, err := os.ReadFile(filepath.Join(dir, "package.json"))
	if err != nil {
		return nil, &TSInputError{Msgs: []string{"設定のある根に node_modules/typescript が無い（npm ci などで入れる。対応する版は " + TSSupportedVersions + "）"}}
	}
	var pkg struct {
		Name    string `json:"name"`
		Version string `json:"version"`
	}
	if err := json.Unmarshal(b, &pkg); err != nil || pkg.Name != "typescript" {
		return nil, &TSInputError{Msgs: []string{"node_modules/typescript/package.json が typescript のものでない"}}
	}
	var major, minor int
	if _, err := fmt.Sscanf(pkg.Version, "%d.%d", &major, &minor); err != nil {
		return nil, &TSInputError{Msgs: []string{fmt.Sprintf("TypeScript の版 %q を読めない", pkg.Version)}}
	}
	if major < tsMinMajor || (major == tsMinMajor && minor < tsMinMinor) || major >= tsMaxMajor {
		return nil, &TSInputError{Msgs: []string{fmt.Sprintf("TypeScript %s は対応の外（%s）", pkg.Version, TSSupportedVersions)}}
	}
	return &tsCompiler{Dir: dir, Version: pkg.Version}, nil
}

// nodeEnv は node に渡す環境変数。NODE_OPTIONS・NODE_PATH など NODE_ で始まるものは外す（先に別の台本を読ませない）。
func nodeEnv() []string {
	var env []string
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(strings.ToUpper(kv), "NODE_") {
			env = append(env, kv)
		}
	}
	return env
}

// parseTSFiles は、根の node_modules/typescript を使って import を読む。
// コンパイラが無い・版が対応の外・node が無い・時間切れ・出力に入力のファイルが揃っていないときは TSInputError。
// 読めなかった所（構文の誤り・式で組み立てた指定）は、ファイルごとの Unreadable に返す。
func parseTSFiles(root string, files []string) (map[string]tsParsed, *tsCompiler, error) {
	if len(files) == 0 {
		return map[string]tsParsed{}, nil, nil
	}
	compiler, err := findTypeScript(root)
	if err != nil {
		return nil, nil, err
	}
	node, err := exec.LookPath("node")
	if err != nil {
		return nil, compiler, &TSInputError{Msgs: []string{"node が無い"}}
	}
	type inFile struct {
		Abs string `json:"abs"`
		Rel string `json:"rel"`
	}
	in := struct {
		TS    string   `json:"ts"`
		Files []inFile `json:"files"`
	}{TS: compiler.Dir}
	for _, f := range files {
		in.Files = append(in.Files, inFile{Abs: filepath.Join(root, filepath.FromSlash(f)), Rel: f})
	}
	b, err := json.Marshal(in)
	if err != nil {
		return nil, compiler, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), tsTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, node, "-e", tsImportsScript)
	cmd.Dir = root
	cmd.Env = nodeEnv()
	cmd.Stdin = bytes.NewReader(b)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if ctx.Err() != nil {
		return nil, compiler, &TSInputError{Msgs: []string{fmt.Sprintf("node が %s で終わらない（TypeScript %s）", tsTimeout, compiler.Version)}}
	}
	if err != nil {
		return nil, compiler, &TSInputError{Msgs: []string{fmt.Sprintf("node（TypeScript %s）: %v: %s", compiler.Version, err, firstLine(stderr.String()))}}
	}
	var parsed []tsParsed
	if err := json.Unmarshal(out, &parsed); err != nil {
		return nil, compiler, &TSInputError{Msgs: []string{"node の出力を読めない: " + err.Error()}}
	}
	// 出力に入力のファイルがちょうど 1 回ずつあるかを確かめる（欠けたファイルを import 0 件として通さない）
	result := map[string]tsParsed{}
	want := map[string]bool{}
	for _, f := range files {
		want[f] = true
	}
	for _, p := range parsed {
		if !want[p.Rel] || result[p.Rel].Rel != "" {
			return nil, compiler, &TSInputError{Msgs: []string{"node の出力に、入力に無いか重なったファイルがある: " + p.Rel}}
		}
		result[p.Rel] = p
	}
	var missing []string
	for _, f := range files {
		if _, ok := result[f]; !ok {
			missing = append(missing, f)
		}
	}
	if len(missing) > 0 {
		return nil, compiler, &TSInputError{Msgs: []string{"node の出力に無いファイルがある: " + strings.Join(missing, ", ")}}
	}
	return result, compiler, nil
}

// tsResolveExts は、相対の指定を解いたパスから外して当てる拡張子（ESM の TS は .js と書く）。
var tsResolveExts = []string{".js", ".jsx", ".mjs", ".cjs", ".ts", ".tsx", ".mts", ".cts"}

// TSDenied は、file の import の指定 spec が deny に当たるかを返す。
// 書いたままの指定と、相対の指定（. ・ .. で始まる）をリポジトリの根からのパスに解いたもの（拡張子と /index を外した形も）に当てる。
func TSDenied(deny []string, file, spec string) bool {
	if glob.MatchAny(deny, spec) {
		return true
	}
	if spec != "." && spec != ".." && !strings.HasPrefix(spec, "./") && !strings.HasPrefix(spec, "../") {
		return false
	}
	resolved := path.Join(path.Dir(file), spec)
	cands := []string{resolved}
	for _, ext := range tsResolveExts {
		if strings.HasSuffix(resolved, ext) {
			cands = append(cands, strings.TrimSuffix(resolved, ext))
		}
	}
	for _, c := range cands {
		if strings.HasSuffix(c, "/index") {
			cands = append(cands, strings.TrimSuffix(c, "/index"))
		}
	}
	for _, c := range cands {
		if glob.MatchAny(deny, c) {
			return true
		}
	}
	return false
}

// checkTSDeps は TS の決まりを当て、確かめたファイルの数と、使ったコンパイラの文言を返す。
// 構文の誤り・コンパイラの不具合は blocking（2）。式で組み立てた指定は、そのファイルの注意にして続ける。
func checkTSDeps(root string, cfg *config.Config, files []string, r *Result) (n int, compiler string, blocking []string, err error) {
	td := cfg.Deps.TS
	matched := newGlobHits(td.Rules)
	var targets []string
	for _, f := range files {
		if !IsTSFile(f) || glob.MatchAny(td.Exclude, f) {
			continue
		}
		hit := false
		for i := range td.Rules {
			if matched.match(i, f) {
				hit = true
			}
		}
		if hit {
			targets = append(targets, f)
		}
	}
	if err := matched.unmatched("deps.ts", "TS のファイル"); err != nil {
		return 0, "", nil, err
	}
	parsed, comp, err := parseTSFiles(root, targets)
	if comp != nil {
		compiler = fmt.Sprintf("、TypeScript %s", comp.Version)
	}
	var te *TSInputError
	if errors.As(err, &te) {
		return len(targets), compiler, te.Msgs, nil
	}
	if err != nil {
		return 0, compiler, nil, err
	}
	for _, f := range targets {
		for _, u := range parsed[f].Unreadable {
			if u.Kind == tsUnreadableComputed {
				r.note("%s:%d %s。このファイルのこの指定は確かめていない（deps.ts.exclude に入れると、この注意は消える）", f, u.Line, u.Reason)
			} else {
				blocking = append(blocking, fmt.Sprintf("%s:%d %s", f, u.Line, u.Reason))
			}
		}
		for _, imp := range parsed[f].Imports {
			for _, rule := range td.Rules {
				if glob.MatchAny(rule.From, f) && TSDenied(rule.Deny, f, imp.Spec) {
					r.fail(Finding{Path: fmt.Sprintf("%s:%d", f, imp.Line), Subject: imp.Spec,
						Message: fmt.Sprintf("%s を import している", imp.Spec), Reason: rule.Reason})
				}
			}
		}
	}
	return len(targets), compiler, blocking, nil
}
