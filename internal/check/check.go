// Package check は 4 つの検査（deps・pins・guards・owners）を持つ。どれも LLM・ネットワークを使わない。
package check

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
}

func newResult(name string) *Result {
	return &Result{Check: name, Status: StatusOK, Findings: []Finding{}}
}

func (r *Result) fail(f Finding) {
	r.Status = StatusFail
	r.Findings = append(r.Findings, f)
}
