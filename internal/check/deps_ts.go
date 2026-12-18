package check

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"sort"
	"strings"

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
	Line   int    `json:"line"`
	Reason string `json:"reason"`
}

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

// findTypeScript は、file のディレクトリから根まで上へ node_modules/typescript を探す。
func findTypeScript(root, file string) string {
	for dir := path.Dir(file); ; dir = path.Dir(dir) {
		cand := filepath.Join(root, filepath.FromSlash(dir), "node_modules", "typescript")
		if _, err := os.Stat(filepath.Join(cand, "package.json")); err == nil {
			return cand
		}
		if dir == "." || dir == "/" {
			return ""
		}
	}
}

// parseTSFiles は、ファイルごとに近い node_modules/typescript を使って import を読む。
// コンパイラが無い・node が無い・構文の誤り・式で組み立てた指定は TSInputError にする。
func parseTSFiles(root string, files []string) (map[string]tsParsed, error) {
	groups := map[string][]string{}
	var missing []string
	for _, f := range files {
		tsDir := findTypeScript(root, f)
		if tsDir == "" {
			missing = append(missing, f)
			continue
		}
		groups[tsDir] = append(groups[tsDir], f)
	}
	if len(missing) > 0 {
		return nil, &TSInputError{Msgs: []string{fmt.Sprintf("node_modules/typescript が無い（npm ci などで入れる）: %s", strings.Join(missing, ", "))}}
	}
	if len(groups) == 0 {
		return map[string]tsParsed{}, nil
	}
	node, err := exec.LookPath("node")
	if err != nil {
		return nil, &TSInputError{Msgs: []string{"node が無い"}}
	}
	result := map[string]tsParsed{}
	var unreadable []string
	tsDirs := make([]string, 0, len(groups))
	for d := range groups {
		tsDirs = append(tsDirs, d)
	}
	sort.Strings(tsDirs)
	for _, tsDir := range tsDirs {
		type inFile struct {
			Abs string `json:"abs"`
			Rel string `json:"rel"`
		}
		in := struct {
			TS    string   `json:"ts"`
			Files []inFile `json:"files"`
		}{TS: tsDir}
		for _, f := range groups[tsDir] {
			in.Files = append(in.Files, inFile{Abs: filepath.Join(root, filepath.FromSlash(f)), Rel: f})
		}
		b, err := json.Marshal(in)
		if err != nil {
			return nil, err
		}
		cmd := exec.Command(node, "-e", tsImportsScript)
		cmd.Stdin = bytes.NewReader(b)
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		out, err := cmd.Output()
		if err != nil {
			return nil, &TSInputError{Msgs: []string{fmt.Sprintf("node（%s）: %v: %s", tsDir, err, strings.TrimSpace(stderr.String()))}}
		}
		var parsed []tsParsed
		if err := json.Unmarshal(out, &parsed); err != nil {
			return nil, &TSInputError{Msgs: []string{"node の出力を読めない: " + err.Error()}}
		}
		for _, p := range parsed {
			for _, u := range p.Unreadable {
				unreadable = append(unreadable, fmt.Sprintf("%s:%d %s", p.Rel, u.Line, u.Reason))
			}
			result[p.Rel] = p
		}
	}
	if len(unreadable) > 0 {
		return nil, &TSInputError{Msgs: unreadable}
	}
	return result, nil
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

// checkTSDeps は TS の決まりを当て、確かめたファイルの数を返す。
func checkTSDeps(root string, cfg *config.Config, files []string, r *Result) (int, error) {
	rules := cfg.Deps.TS.Rules
	matched := make([]int, len(rules))
	var targets []string
	for _, f := range files {
		if !IsTSFile(f) {
			continue
		}
		hit := false
		for i, rule := range rules {
			if glob.MatchAny(rule.From, f) {
				matched[i]++
				hit = true
			}
		}
		if hit {
			targets = append(targets, f)
		}
	}
	if err := unmatchedRules("deps.ts", rules, matched, " TS のファイル"); err != nil {
		return 0, err
	}
	parsed, err := parseTSFiles(root, targets)
	if err != nil {
		return 0, err
	}
	for _, f := range targets {
		for _, imp := range parsed[f].Imports {
			for _, rule := range rules {
				if glob.MatchAny(rule.From, f) && TSDenied(rule.Deny, f, imp.Spec) {
					r.fail(Finding{Path: fmt.Sprintf("%s:%d", f, imp.Line), Subject: imp.Spec,
						Message: fmt.Sprintf("%s を import している", imp.Spec), Reason: rule.Reason})
				}
			}
		}
	}
	return len(targets), nil
}
