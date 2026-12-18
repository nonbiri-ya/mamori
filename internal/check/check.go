// Package check は 4 つの検査（deps・pins・guards・owners）を持つ。どれも LLM・ネットワークを使わない。
package check

import "fmt"

// 検査の名前。
const (
	Deps   = "deps"
	Pins   = "pins"
	Guards = "guards"
	Owners = "owners"
)

// All は検査の名前を流す順に並べたもの。
var All = []string{Deps, Pins, Guards, Owners}

// 検査の結果の状態。
const (
	StatusOK      = "ok"
	StatusFail    = "fail"
	StatusSkipped = "skipped"
	// StatusError は検査ができなかった（終了の番号 2）。ほかの検査の結果は出す。
	StatusError = "error"
)

// Finding は落ちた理由の 1 件。
type Finding struct {
	// Path は当たったファイル（リポジトリの根からの相対）。無いこともある。
	Path string `json:"path,omitempty"`
	// Subject は検査ごとの対象（import パス・試験の名前など）。
	Subject string `json:"subject,omitempty"`
	Message string `json:"message"`
	// Reason は設定に書いた理由。
	Reason string `json:"reason,omitempty"`
}

// Result は 1 つの検査の結果。
type Result struct {
	Check    string    `json:"check"`
	Status   string    `json:"status"`
	Summary  string    `json:"summary"`
	Findings []Finding `json:"findings"`
	// Notes は落とさない注意（読めなかったので確かめていない所など）。
	Notes []string `json:"notes"`
	// Error は検査ができなかったわけ（Status が StatusError のとき）。
	Error string `json:"error,omitempty"`
}

func newResult(name string) *Result {
	return &Result{Check: name, Status: StatusOK, Findings: []Finding{}, Notes: []string{}}
}

// ErrorResult は、検査ができなかったことを結果にする。
func ErrorResult(name string, err error) *Result {
	r := newResult(name)
	r.Status = StatusError
	r.Error = err.Error()
	r.Summary = "検査ができない"
	return r
}

func (r *Result) note(format string, a ...any) {
	r.Notes = append(r.Notes, fmt.Sprintf(format, a...))
}

func (r *Result) fail(f Finding) {
	r.Status = StatusFail
	r.Findings = append(r.Findings, f)
}
