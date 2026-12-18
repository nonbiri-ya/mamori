package check

import (
	"fmt"
	"strings"

	"github.com/nonbiri-ya/mamori/internal/config"
	"github.com/nonbiri-ya/mamori/internal/glob"
)

// OwnersOf は、パスを持つ部品の名前を返す（0 個・2 個以上もありうる）。
func OwnersOf(cfg *config.Config, p string) []string {
	var names []string
	for i := range cfg.Components {
		if cfg.Components[i].Owns(p) {
			names = append(names, cfg.Components[i].Name)
		}
	}
	return names
}

// IsOwnerExempt は、持ち主の検査の対象外（生成物・除外・mamori 自身の表）かを返す。
func IsOwnerExempt(cfg *config.Config, p string) bool {
	return p == config.FileName || p == cfg.PinsPath() ||
		glob.MatchAny(cfg.Owners.Generated, p) || glob.MatchAny(cfg.Owners.Exclude, p)
}

// CheckOwners は、どの部品にも属さないファイルと、2 つ以上の部品に属するファイルを落とす。
func CheckOwners(cfg *config.Config, files []string) *Result {
	r := newResult(Owners)
	checked := 0
	for _, f := range files {
		if IsOwnerExempt(cfg, f) {
			continue
		}
		checked++
		switch owners := OwnersOf(cfg, f); len(owners) {
		case 0:
			r.fail(Finding{Path: f, Message: "どの部品にも属さない（components の paths に足すか、owners.generated・owners.exclude に足す）"})
		case 1:
		default:
			r.fail(Finding{Path: f, Subject: strings.Join(owners, ","), Message: fmt.Sprintf("持ち主が %d つある（%s）。1 つにする", len(owners), strings.Join(owners, "・"))})
		}
	}
	r.Summary = fmt.Sprintf("%d ファイルを確かめた（対象外 %d）", checked, len(files)-checked)
	return r
}
