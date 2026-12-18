# mamori

決定的な守りの検査の道具。LLM・ネットワークは使わない。作業指示書は nonbiri-ya/notes の 03_Task/open/20261218_守りの道具mamori/作業指示書_mamori.md。

mamori は「検査」だけを持つ。いつ流すか（作業役の編集の後・CI・PR の前）と、止まったときにどう動くかは、ハーネス（フック・スキル）と各リポジトリの CI が持つ。

## 入れ方

```sh
go install github.com/nonbiri-ya/mamori/cmd/mamori@<版>
# このリポジトリの中なら
go run ./cmd/mamori check
```

Go の版は `mise.toml`（ふたば会計と同じ 1.27.5）。

## コマンド

| コマンド | すること |
|---|---|
| `mamori check [--only deps,pins,guards,owners] [--test-json <ファイル\|->] [--strict] [--json]` | 検査を流す。`--test-json` は `go test -json` の出力（`-` で標準入力） |
| `mamori pin <path>...` | ファイル（ディレクトリなら下の全部）を固定したファイルの表に足す |
| `mamori diff --base <ref> [--json]` | 基点と今の間の、表（固定・守りの試験・依存の決まり・持ち主）の変更を、PR の文に貼る形で出す |
| `mamori contract <path> [--json]` | ファイルの部品・依存の決まり・守りの試験・設計の節・固定を出す（作業役の指示書に抜いて渡す用） |
| `mamori version` | 版を出す |

どのコマンドも `-C <dir>` で場所を変えられる（そこから上へ `.mamori.yaml` を探す）。

終了の番号: **0** 通る・**1** 落ちる・**2** 設定の誤り（使い方の誤り・`go list` が流れないなど、検査ができないときも 2）。`mamori pin` で表と中身の違うファイルを足そうとしたときは 1。

## 検査

| 検査 | 落ちるとき |
|---|---|
| deps | Go: `from` のパッケージが `deny` のパッケージを import している（`transitive: true` なら間接の依存も）。TS: `from` のファイルの import の指定が `deny` に当たる |
| pins | `.mamori/pins.txt` のファイルが書き換わった・消えた |
| guards | 守りの試験が流れていない（消えた・名前が変わった・`-run` で外れた）・1 回でも skip・fail した・試験の出来事が 0 件。`--test-json` が無ければ飛ばす（`--strict` なら落ちる） |
| owners | どの部品にも属さないファイル（生成物・除外を除く）、2 つ以上の部品に属するファイル |

- 対象のファイルは `git ls-files --cached --others --exclude-standard`（git が無視するファイルは見ない）
- Go は `go list -e -deps -json ./...` で主のモジュールのパッケージを読み、違反したファイルは `go/parser` で import だけ読んで示す
- TS（`.ts .tsx .mts .cts .js .jsx .mjs .cjs`、`.d.ts` を除く）は字句で読む: `import … from`・`import "x"`・`export … from`・`import("x")`・`require("x")`。コメントと文字列の中は読まない。文字列を組み立てた指定と、正規表現の字句の中の引用符は扱わない
- TS の `deny` は、指定を書いたまま（`react`・`@app/ui`）と、相対の指定（`./`・`../`）をリポジトリの根からのパスに解いたもの（拡張子なし）の両方に当てる。ディレクトリは `web/ui/**` の形で書く

## 設定

リポジトリの根の `.mamori.yaml`（YAML 1.2。知らない項目は設定の誤り）。パスはリポジトリの根からの `/` 区切り。glob は `*`・`?`・`[...]` と `**`（0 個以上の階層。`a/**` は `a` 自身も含む）。

```yaml
version: 1
components:                 # 持ち主の表（パス → 部品）
  - name: engine
    description: 帳簿の計算。I/O を持たない
    paths: ["backend/internal/ledger/**"]
    exclude: []
    design: ["docs/23_設計.md#論点 7"]   # contract に出す設計の節
owners:
  generated: ["**/*.gen.go"]   # 生成物。持ち主が無くても落ちない
  exclude: ["README.md"]
deps:
  go:
    dir: backend               # go.mod のあるディレクトリ
    tests: false               # true なら試験のファイルの import も見る
    rules:
      - from: ["example.com/app/internal/ledger/**"]     # import パスの glob
        deny: ["database/sql", "net/http", "example.com/app/internal/ledgerstore/**"]
        reason: エンジンは I/O を持たない
        transitive: false
  ts:
    rules:
      - from: ["web/src/domain/**"]                     # ファイルの glob
        deny: ["react", "web/src/ui/**"]
        reason: 決まりの層は画面を知らない
pins:
  file: .mamori/pins.txt       # 既定
guards:
  - name: TestRecordIntoClosedYear      # go test -json の Test（サブテストは TestA/case）
    package: example.com/app/internal/ledgerstore   # 省略するとどのパッケージでもよい
    reason: 締めた年度は変えない
    component: engine          # contract で、この部品のファイルに出す
```

`reason`（理由）は依存の決まり・守りの試験の全部に要る。`.mamori.yaml` と表そのものは、持ち主の検査の対象外。

### 固定したファイルの表

`.mamori/pins.txt` は `sha256sum` と同じ形（`<sha256>  <パス>`）。足すのは `mamori pin` だけで、表にあって中身が違うファイルは足さない（書き換えを表の上書きで黙らせない）。表を手で直したとき・行を消したときは、`mamori diff --base origin/develop` の出力を PR の文に貼る。

## 決めたこと

- **依存の向きは自前で検査し、depguard の設定は生成しない。** depguard（golangci-lint）は「ファイルの glob → 使ってはいけない import と理由」を書けて Go の直の import には足りるが、(1) TS に当てられない、(2) 間接の依存を見ない、(3) `contract` が同じ表から決まりを引く必要があり、表を mamori と `.golangci.yml` の 2 か所に持つと食い違う、(4) golangci-lint の版と設定の形（v1・v2）に引きずられる。`go list -deps -json` は標準の道具だけで決定的に読めるので、表は `.mamori.yaml` の 1 か所に置く。depguard を使っている所は、そのまま併用してよい
- 持ち主が 2 つあるファイルは落とす（「先に書いた部品が勝つ」にすると、`contract` で出す決まりが並び順で変わる）。広い部品から狭い部品を外すのは `exclude` で書く
- guards は 1 回でも skip したら落とす（同じ名前の試験が 2 つのパッケージにあって片方だけ skip された場合も拾う）
- 依存は Go の標準と YAML の読み（`go.yaml.in/yaml/v3` v3.0.4。YAML の組織が保守している yaml.v3 の後継。`gopkg.in/yaml.v3` は保守が止まっている）だけ

## 試験

```sh
go test ./...          # 単体の試験と、合成のリポジトリを一時ディレクトリに作る通しの試験（internal/cli/e2e_test.go）
golangci-lint run ./...
go test -json -count=1 ./... > /tmp/t.json && go run ./cmd/mamori check --strict --test-json /tmp/t.json   # mamori 自身の検査
```

実データは使わない。通しの試験は、Go のモジュール・TS・SQL を持つ合成のリポジトリを作り、決まりを破る変更（import・相対の import・SQL の書き換えと消し・試験の skip と改名・持ち主の無いファイル）が全部落ちることを確かめる。
