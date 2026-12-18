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
}

// CheckGuards は、go test -json の出力を読み、守りの試験が全部流れて 1 回以上 pass したかを見る。
// 流れていない（消えた・名前が変わった・-run で外れた）、1 回でも skip・fail は落ちる。試験の出来事が 0 件なら全部落ちる。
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
			if ev.Test != g.Name || (g.Package != "" && !glob.Match(g.Package, ev.Package)) {
				continue
			}
			switch ev.Action {
			case "run":
				counts[i].Run++
			case "pass":
				counts[i].Pass++
			case "fail":
				counts[i].Fail++
			case "skip":
				counts[i].Skip++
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
		case c.Pass == 0:
			f.Message = "pass が 0 回（途中で止まった）"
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
