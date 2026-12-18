package check

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"github.com/nonbiri-ya/mamori/internal/config"
	"github.com/nonbiri-ya/mamori/internal/glob"
)

// testEvent は go test -json の 1 行（test2json の形）。
type testEvent struct {
	Action  string `json:"Action"`
	Package string `json:"Package"`
	Test    string `json:"Test"`
}

// GuardCount は 1 つの守りの試験の数え。
type GuardCount struct {
	Run  int `json:"run"`
	Pass int `json:"pass"`
	Fail int `json:"fail"`
	Skip int `json:"skip"`
	// Sub は、守りの試験の下のサブテスト（名前/…）の数え。
	SubRun  int `json:"sub_run"`
	SubDone int `json:"sub_done"`
	SubFail int `json:"sub_fail"`
	SubSkip int `json:"sub_skip"`
}

// CheckGuards は、go test -json の出力を読み、守りの試験が全部流れて 1 回以上 pass したかを見る。
// 流れていない（消えた・名前が変わった・-run で外れた）、1 回でも skip・fail（下のサブテストも）、結果の無い実行は落ちる。
// 試験の出来事が 0 件なら全部落ちる。
func CheckGuards(cfg *config.Config, testJSON io.Reader) (*Result, error) {
	r := newResult(Guards)
	counts := make([]GuardCount, len(cfg.Guards))
	events := 0
	sc := bufio.NewScanner(testJSON)
	sc.Buffer(make([]byte, 0, 64*1024), 16*1024*1024)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		// go test -json はビルドの誤りなどを JSON でない行で出すことがある
		if !strings.HasPrefix(line, "{") {
			continue
		}
		var ev testEvent
		if err := json.Unmarshal([]byte(line), &ev); err != nil {
			continue
		}
		if ev.Test == "" {
			continue
		}
		events++
		for i, g := range cfg.Guards {
			if g.Package != "" && !glob.Match(g.Package, ev.Package) {
				continue
			}
			c := &counts[i]
			switch {
			case ev.Test == g.Name:
				switch ev.Action {
				case "run":
					c.Run++
				case "pass":
					c.Pass++
				case "fail":
					c.Fail++
				case "skip":
					c.Skip++
				}
			case strings.HasPrefix(ev.Test, g.Name+"/"):
				switch ev.Action {
				case "run":
					c.SubRun++
				case "pass":
					c.SubDone++
				case "fail":
					c.SubDone++
					c.SubFail++
				case "skip":
					c.SubDone++
					c.SubSkip++
				}
			}
		}
	}
	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("go test -json の出力を読めない: %w", err)
	}
	for i, g := range cfg.Guards {
		c := counts[i]
		f := Finding{Subject: g.Name, Reason: g.Reason}
		switch {
		case events == 0:
			f.Message = "試験の出来事が 0 件（go test -json の出力でない・試験が 1 つも流れていない）"
		case c.Run == 0 && c.Pass == 0:
			f.Message = "流れていない（消えた・名前が変わった・-run で外れた）"
		case c.Fail > 0:
			f.Message = fmt.Sprintf("落ちた（fail %d 回）", c.Fail)
		case c.Skip > 0:
			f.Message = fmt.Sprintf("skip された（%d 回）", c.Skip)
		case c.SubFail > 0:
			f.Message = fmt.Sprintf("サブテストが落ちた（fail %d 回）", c.SubFail)
		case c.SubSkip > 0:
			f.Message = fmt.Sprintf("サブテストが skip された（%d 回）", c.SubSkip)
		case c.Pass == 0:
			f.Message = "pass が 0 回（途中で止まった）"
		case c.Run > c.Pass || c.SubRun > c.SubDone:
			f.Message = fmt.Sprintf("結果の無い実行がある（run %d・pass %d、サブテストの run %d・結果 %d）", c.Run, c.Pass, c.SubRun, c.SubDone)
		default:
			continue
		}
		if g.Package != "" {
			f.Message += fmt.Sprintf("（パッケージ %s）", g.Package)
		}
		r.fail(f)
	}
	r.Summary = fmt.Sprintf("守りの試験 %d、試験の出来事 %d 件を読んだ", len(cfg.Guards), events)
	return r, nil
}
