// Package cli は mamori のコマンドを持つ。終了の番号は 0（通る）・1（落ちる）・2（設定の誤り・使い方の誤り・検査ができない）。
package cli

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/nonbiri-ya/mamori/internal/check"
	"github.com/nonbiri-ya/mamori/internal/config"
	"github.com/nonbiri-ya/mamori/internal/contract"
	"github.com/nonbiri-ya/mamori/internal/diff"
	"github.com/nonbiri-ya/mamori/internal/gitx"
)

// Version は mamori の版。
const Version = "0.1.0"

// 終了の番号。
const (
	ExitOK    = 0
	ExitFail  = 1
	ExitError = 2
)

const usage = `mamori ` + Version + ` — 決定的な守りの検査

使い方:
  mamori check [--only deps,pins,guards,owners] [--test-json <ファイル|->] [--strict] [--json] [-C <dir>]
  mamori pin <path>... [--json] [-C <dir>]
  mamori diff --base <ref> [--json] [-C <dir>]
  mamori contract <path> [--json] [-C <dir>]
  mamori version

設定はリポジトリの根の .mamori.yaml。
終了の番号は 0（通る）・1（落ちる。diff は守りを緩めうる変更がある）・2（設定・入力の誤り、検査ができない）。
check は、検査の 1 つができなくても、ほかの検査の結果を出す。
`

// env はコマンドの入出力。
type env struct {
	stdin          io.Reader
	stdout, stderr io.Writer
}

// Run はコマンドを流し、終了の番号を返す。
func Run(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	e := &env{stdin: stdin, stdout: stdout, stderr: stderr}
	if len(args) == 0 {
		fmt.Fprint(stderr, usage)
		return ExitError
	}
	var code int
	var err error
	switch args[0] {
	case "check":
		code, err = e.check(args[1:])
	case "pin":
		code, err = e.pin(args[1:])
	case "diff":
		code, err = e.diff(args[1:])
	case "contract":
		code, err = e.contract(args[1:])
	case "version", "--version", "-v":
		fmt.Fprintln(stdout, "mamori", Version)
		return ExitOK
	case "help", "--help", "-h":
		fmt.Fprint(stdout, usage)
		return ExitOK
	default:
		fmt.Fprintf(stderr, "知らないコマンド %q\n\n%s", args[0], usage)
		return ExitError
	}
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Fprint(stdout, usage)
			return ExitOK
		}
		var ue usageError
		var te *check.TSInputError
		msg := err.Error()
		if !config.IsConfigError(err) && !errors.As(err, &ue) && !errors.As(err, &te) {
			msg = "検査ができない: " + msg
		}
		e.reportError(args[1:], ExitError, msg)
		return ExitError
	}
	return code
}

// errorReport は、--json のときに、終了の番号 2 などの誤りを標準出力へ出す形。
type errorReport struct {
	OK    bool   `json:"ok"`
	Exit  int    `json:"exit"`
	Error string `json:"error"`
}

// reportError は誤りを標準エラーに出し、--json なら標準出力にも JSON で出す。
func (e *env) reportError(args []string, code int, msg string) {
	fmt.Fprintln(e.stderr, "mamori: "+msg)
	if slices.Contains(args, "--json") || slices.Contains(args, "-json") {
		_ = e.writeJSON(errorReport{OK: false, Exit: code, Error: msg})
	}
}

// usageError は使い方の誤り。
type usageError struct{ msg string }

func (u usageError) Error() string { return "使い方の誤り: " + u.msg }

// parse はフラグと位置の引数を混ぜて書けるように読む。
func parse(fs *flag.FlagSet, args []string) ([]string, error) {
	fs.SetOutput(io.Discard)
	var pos []string
	for {
		if err := fs.Parse(args); err != nil {
			if errors.Is(err, flag.ErrHelp) {
				return nil, err
			}
			return nil, usageError{err.Error()}
		}
		args = fs.Args()
		if len(args) == 0 {
			return pos, nil
		}
		if args[0] == "--" {
			return append(pos, args[1:]...), nil
		}
		pos = append(pos, args[0])
		args = args[1:]
	}
}

// load は -C のディレクトリから上へ設定を探して読む。
func load(dir string) (root string, cfg *config.Config, err error) {
	root, err = config.Find(dir)
	if err != nil {
		return "", nil, err
	}
	cfg, err = config.Load(filepath.Join(root, config.FileName))
	return root, cfg, err
}

func (e *env) writeJSON(v any) error {
	enc := json.NewEncoder(e.stdout)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

// checkReport は mamori check --json の形。
type checkReport struct {
	OK      bool            `json:"ok"`
	Exit    int             `json:"exit"`
	Root    string          `json:"root"`
	Results []*check.Result `json:"results"`
}

func (e *env) check(args []string) (int, error) {
	fs := flag.NewFlagSet("check", flag.ContinueOnError)
	dir := fs.String("C", ".", "")
	only := fs.String("only", "", "")
	testJSON := fs.String("test-json", "", "")
	strict := fs.Bool("strict", false, "")
	asJSON := fs.Bool("json", false, "")
	pos, err := parse(fs, args)
	if err != nil {
		return 0, err
	}
	if len(pos) > 0 {
		return 0, usageError{"check は位置の引数を取らない: " + strings.Join(pos, " ")}
	}
	selected := check.All
	if *only != "" {
		selected = nil
		for _, n := range strings.Split(*only, ",") {
			n = strings.TrimSpace(n)
			if !slices.Contains(check.All, n) {
				return 0, usageError{fmt.Sprintf("--only に知らない検査 %q（%s）", n, strings.Join(check.All, ","))}
			}
			selected = append(selected, n)
		}
	}
	root, cfg, err := load(*dir)
	if err != nil {
		return 0, err
	}
	var files []string
	if slices.Contains(selected, check.Deps) || slices.Contains(selected, check.Owners) {
		if files, err = gitx.ListFiles(root); err != nil {
			return 0, err
		}
	}
	rep := checkReport{OK: true, Exit: ExitOK, Root: root}
	for _, name := range check.All {
		if !slices.Contains(selected, name) {
			continue
		}
		var r *check.Result
		switch name {
		case check.Deps:
			r, err = check.CheckDeps(root, cfg, files)
		case check.Pins:
			r, err = check.CheckPins(root, cfg)
		case check.Owners:
			r = check.CheckOwners(cfg, files)
		case check.Guards:
			r, err = e.guards(cfg, *testJSON, *strict)
		}
		if err != nil {
			// 検査の 1 つができなくても、ほかの検査の結果は出す
			r = check.ErrorResult(name, err)
		}
		switch r.Status {
		case check.StatusError:
			rep.OK = false
			rep.Exit = ExitError
		case check.StatusFail:
			rep.OK = false
			if rep.Exit == ExitOK {
				rep.Exit = ExitFail
			}
		}
		rep.Results = append(rep.Results, r)
	}
	if *asJSON {
		if err := e.writeJSON(rep); err != nil {
			return 0, err
		}
	} else {
		e.printCheck(rep)
	}
	return rep.Exit, nil
}

func (e *env) guards(cfg *config.Config, testJSON string, strict bool) (*check.Result, error) {
	if len(cfg.Guards) == 0 {
		return &check.Result{Check: check.Guards, Status: check.StatusSkipped, Summary: "守りの試験の一覧が無い", Findings: []check.Finding{}, Notes: []string{}}, nil
	}
	if testJSON == "" {
		r := &check.Result{Check: check.Guards, Status: check.StatusSkipped, Summary: "--test-json が無いので飛ばした（--strict なら落ちる）", Findings: []check.Finding{}, Notes: []string{}}
		if strict {
			r.Status = check.StatusFail
			r.Findings = append(r.Findings, check.Finding{Message: "--strict では --test-json（go test -json の出力）が要る"})
		}
		return r, nil
	}
	in := e.stdin
	if testJSON != "-" {
		f, err := os.Open(testJSON)
		if err != nil {
			return nil, err
		}
		defer f.Close()
		in = f
	}
	return check.CheckGuards(cfg, in)
}

var statusLabel = map[string]string{check.StatusOK: "通る", check.StatusFail: "落ちる", check.StatusSkipped: "飛ばした", check.StatusError: "検査ができない"}

func (e *env) printCheck(rep checkReport) {
	w := e.stdout
	fmt.Fprintf(w, "mamori check（%s）\n", rep.Root)
	failed, errored := 0, 0
	for _, r := range rep.Results {
		fmt.Fprintf(w, "\n[%s] %s: %s\n", statusLabel[r.Status], r.Check, r.Summary)
		switch r.Status {
		case check.StatusFail:
			failed++
		case check.StatusError:
			errored++
			fmt.Fprintf(w, "  - %s\n", r.Error)
		}
		for _, f := range r.Findings {
			loc := f.Path
			if loc == "" {
				loc = f.Subject
			}
			if loc != "" {
				fmt.Fprintf(w, "  - %s: %s\n", loc, f.Message)
			} else {
				fmt.Fprintf(w, "  - %s\n", f.Message)
			}
			if f.Reason != "" {
				fmt.Fprintf(w, "    理由: %s\n", f.Reason)
			}
		}
		for _, n := range r.Notes {
			fmt.Fprintf(w, "  注意: %s\n", n)
		}
	}
	switch {
	case errored > 0:
		fmt.Fprintf(w, "\n結果: 検査ができない（%d つの検査）。落ちた検査 %d\n", errored, failed)
	case failed > 0:
		fmt.Fprintf(w, "\n結果: 落ちる（%d つの検査）\n", failed)
	default:
		fmt.Fprintln(w, "\n結果: 通る")
	}
}

func (e *env) pin(args []string) (int, error) {
	fs := flag.NewFlagSet("pin", flag.ContinueOnError)
	dir := fs.String("C", ".", "")
	asJSON := fs.Bool("json", false, "")
	pos, err := parse(fs, args)
	if err != nil {
		return 0, err
	}
	if len(pos) == 0 {
		return 0, usageError{"pin には固定するパスを 1 つ以上渡す"}
	}
	root, cfg, err := load(*dir)
	if err != nil {
		return 0, err
	}
	cwd, err := filepath.Abs(*dir)
	if err != nil {
		return 0, err
	}
	files, err := gitx.ListFiles(root)
	if err != nil {
		return 0, err
	}
	results, err := check.AddPins(root, cwd, cfg, pos, files)
	var conflict *check.PinConflictError
	if errors.As(err, &conflict) {
		e.reportError(args, ExitFail, conflict.Error())
		return ExitFail, nil
	}
	if err != nil {
		return 0, err
	}
	if *asJSON {
		return ExitOK, e.writeJSON(map[string]any{"pins_file": cfg.PinsPath(), "results": results})
	}
	for _, r := range results {
		label := "足した"
		if r.Status == check.PinUnchanged {
			label = "表にある（同じ中身）"
		}
		fmt.Fprintf(e.stdout, "%s: %s（%s…）\n", label, r.Path, r.SHA256[:12])
	}
	fmt.Fprintf(e.stdout, "表: %s（表の変更は mamori diff --base <ref> で PR の文に出す）\n", cfg.PinsPath())
	return ExitOK, nil
}

func (e *env) diff(args []string) (int, error) {
	fs := flag.NewFlagSet("diff", flag.ContinueOnError)
	dir := fs.String("C", ".", "")
	base := fs.String("base", "", "")
	asJSON := fs.Bool("json", false, "")
	pos, err := parse(fs, args)
	if err != nil {
		return 0, err
	}
	if *base == "" || len(pos) > 0 {
		return 0, usageError{"diff は --base <ref> だけを取る"}
	}
	root, cfg, err := load(*dir)
	if err != nil {
		return 0, err
	}
	head := diff.Side{Config: cfg}
	if head.Pins, err = check.LoadPins(root, cfg); err != nil {
		return 0, err
	}
	baseSide, err := loadBase(root, *base)
	if err != nil {
		return 0, err
	}
	changes := diff.Compare(baseSide, head)
	// 守りを緩めうる変更があれば 1。緩めてよいかは、PR のマージで人が決める。基点に設定が無ければ（mamori を入れる変更）緩めるものは無い
	loosening := diff.Loosening(changes)
	if baseSide.Missing {
		loosening = 0
	}
	code := ExitOK
	if loosening > 0 {
		code = ExitFail
	}
	if *asJSON {
		return code, e.writeJSON(map[string]any{"base": *base, "base_has_config": !baseSide.Missing, "loosening": loosening, "changes": nonNil(changes)})
	}
	fmt.Fprint(e.stdout, diff.Markdown(*base, changes, loosening))
	return code, nil
}

// loadBase は基点の設定と表を読む。基点に設定が無ければ空の表とする（mamori を入れる PR）。
func loadBase(root, ref string) (diff.Side, error) {
	b, found, err := gitx.Show(root, ref, config.FileName)
	if err != nil {
		return diff.Side{}, err
	}
	side := diff.Side{Config: &config.Config{Version: config.SupportedVersion}}
	if !found {
		side.Missing = true
		return side, nil
	}
	if side.Config, err = config.Parse(b); err != nil {
		return diff.Side{}, fmt.Errorf("基点 %s の %w", ref, err)
	}
	pb, found, err := gitx.Show(root, ref, side.Config.PinsPath())
	if err != nil || !found {
		return side, err
	}
	if side.Pins, err = check.ParsePins(pb); err != nil {
		return diff.Side{}, fmt.Errorf("基点 %s の %w", ref, err)
	}
	return side, nil
}

func nonNil(c []diff.Change) []diff.Change {
	if c == nil {
		return []diff.Change{}
	}
	return c
}

func (e *env) contract(args []string) (int, error) {
	fs := flag.NewFlagSet("contract", flag.ContinueOnError)
	dir := fs.String("C", ".", "")
	asJSON := fs.Bool("json", false, "")
	pos, err := parse(fs, args)
	if err != nil {
		return 0, err
	}
	if len(pos) != 1 {
		return 0, usageError{"contract にはファイルを 1 つ渡す"}
	}
	root, cfg, err := load(*dir)
	if err != nil {
		return 0, err
	}
	abs := pos[0]
	if !filepath.IsAbs(abs) {
		cwd, err := filepath.Abs(*dir)
		if err != nil {
			return 0, err
		}
		abs = filepath.Join(cwd, abs)
	}
	rel, err := filepath.Rel(root, abs)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return 0, usageError{pos[0] + " はリポジトリの外"}
	}
	c, err := contract.For(root, cfg, filepath.ToSlash(rel))
	if err != nil {
		return 0, err
	}
	if *asJSON {
		return ExitOK, e.writeJSON(c)
	}
	fmt.Fprint(e.stdout, c.Text())
	return ExitOK, nil
}
