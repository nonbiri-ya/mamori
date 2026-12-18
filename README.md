# mamori

決定的な守りの検査の道具。LLM・ネットワークは使わない。

> **TS の決まりを書いたリポジトリでは、mamori はそのリポジトリの `node_modules/typescript` のコードを node で走らせる。信用できないリポジトリ（人の PR のブランチ・取ってきたリポジトリ）では流さない。** mamori が走らせるのは、ほかに `git` と `go list` だけ。

作業指示書は nonbiri-ya/notes の 03_Task/open/20261218_守りの道具mamori/作業指示書_mamori.md。

mamori は「検査」だけを持つ。いつ流すか（作業役の編集の後・CI・PR の前）と、止まったときにどう動くかは、ハーネス（フック・スキル）と各リポジトリの CI が持つ。

## 入れ方

```sh
# 非公開のリポジトリなので GOPRIVATE と GitHub の認証が要る。版のタグはマージの後に付ける
GOPRIVATE=github.com/nonbiri-ya go install github.com/nonbiri-ya/mamori/cmd/mamori@<版>
# このリポジトリの中なら
go run ./cmd/mamori check
```

TS の決まりを書いたリポジトリでは、`node` と、設定のある根（`.mamori.yaml` の置き場）の `node_modules/typescript`（`npm ci` などで入れたもの）が要る。対応する TypeScript の版は **3.9 以上 7 未満**（7 は `createSourceFile` を持つ入口が無い）。範囲の外なら、版を名指しして終了の番号 2 にする。確かめた版は 5.9.3（mamori の試験が固定して使う）と、レビューで流した 3.9.10・4.9.5・6.0.3。JS だけのリポジトリで JS に決まりを書くときも typescript を入れる。`npm ci` をしていない場所（Go だけの CI のジョブ・フック）では `--only pins,owners,guards` で外す。

Go の版は `mise.toml`（ふたば会計と同じ 1.27.5）。

## コマンド

| コマンド | すること |
|---|---|
| `mamori check [--only deps,pins,guards,owners] [--test-json <ファイル\|->] [--strict] [--json]` | 検査を流す。`--test-json` は `go test -json` の出力（`-` で標準入力） |
| `mamori pin <path>...` | ファイル（ディレクトリなら下の全部）を固定したファイルの表に足す |
| `mamori diff --base <ref> [--json]` | 基点と今の間の、表（固定・守りの試験・依存の決まり・検査の範囲の設定・持ち主）の変更を、PR の文に貼る形で出す。守りを緩めうる変更があれば終了の番号 1（緩めてよいかは PR のマージで人が決める）。基点に設定が無い（mamori を入れる変更）なら 0 |
| `mamori contract <path> [--json]` | ファイルの部品・依存の決まり・守りの試験・設計の節・固定を出す（作業役の指示書に抜いて渡す用） |
| `mamori version` | 版を出す |

どのコマンドも `-C <dir>` で場所を変えられる（そこから上へ `.mamori.yaml` を探す）。

終了の番号: **0** 通る・**1** 落ちる・**2** 設定・入力の誤り（使い方の誤り、当たらない決まり、TS の構文の誤り・コンパイラが無い・版が対応の外、間接の決まりから辿れるのに `go list` で読めない外のパッケージなど、検査ができないときも 2）。`check` は、検査の 1 つができなくても、ほかの検査の結果を出す（できなかった検査は `[検査ができない]`、`--json` では `status: "error"`）。落とさない「注意」（`--json` の `notes`）は終了の番号を変えない。`mamori pin` で表と中身の違うファイルを足そうとしたときは 1。`--json` のときは、2 で終わる誤りも標準出力に `{"ok": false, "exit": 2, "error": "…"}` で出す（`root` は機械ごとの絶対パス）。`-h` で使い方を出す。

## 検査

| 検査 | 落ちるとき |
|---|---|
| deps | Go: `from` のパッケージが `deny` のパッケージを import している（`transitive: true` なら間接の依存も）。Go のファイルを読めない。Go のパッケージが 0。TS: `from` のファイルの import の指定が `deny` に当たる |
| pins | `.mamori/pins.txt` のファイルが書き換わった・消えた・名前の大文字小文字が変わった・普通のファイルでなくなった・リポジトリの外を指すリンクになった・読めない |
| guards | 守りの試験が流れていない（消えた・名前が変わった・`-run` で外れた）・1 回でも skip・fail した（下のサブテスト `名前/…` も）・結果の無い実行がある・試験の出来事が 0 件。`--test-json` が無ければ飛ばす（`--strict` なら落ちる） |
| owners | どの部品にも属さないファイル（生成物・除外を除く）、2 つ以上の部品に属するファイル |

設定の誤り（終了の番号 2）になるもの: `from` の glob のうち、どのパッケージ・ファイルにも当たらないもの（並びの 1 つだけでも）（綴り違い・移動・改名で決まりが黙って効かなくなるのを止める）、どのパスにも当たらない形の glob（末尾の `/`・`//`・`.`・`..` の階層・先頭の `/`）、`---` で区切った 2 つ目の文書。

- 対象のファイルは `git ls-files --cached --others --exclude-standard`（git が無視するファイルは見ない）
- **Go** はモジュールの下の `.go` のファイルを、ビルドの条件（タグ・OS・cgo）に関係なく全部 `go/parser` で読む。モジュールの中の import が、機械・`GOFLAGS`・`CGO_ENABLED` で変わらないようにするため（`go list` の `GoFiles` は、その機械の条件に入るファイルしか持たない）。`go` のツールと同じく、`.`・`_` で始まる名前・`testdata`・`vendor` は見ない。`//go:build ignore` だけのファイル（`go generate` の台本など。ビルドに入らない）と、`deps.go.exclude` に当たるファイルは読まない。ディレクトリを歩いて読むので、git が無視する場所の `.go` も読む（`exclude` で外す）。`go.mod` のある下のディレクトリは別のモジュールなので見ない（入れ子のモジュールは `deps.go.dir` を分けて別の設定で見る）
- Go の間接の依存（`transitive: true`）は、主のモジュールの中は自前で読んだ import（試験のファイルを除く）を辿り、外（標準・ほかのモジュール）は `go list -e -deps -json` の `Deps` を使う。外のパッケージの中の依存は、その機械のビルドの条件で決まる。その機械で読めない外のパッケージ（`syscall/js`・ほかの OS の `x/sys/windows` など）は、間接の決まりのあるパッケージから辿れるなら 2（確かめられない。そのファイルを `deps.go.exclude` に入れると外れる）、辿れないなら注意に出して続ける。`tests: true` なら試験のファイルの import とその先も見る。`//go:linkname` のように import を書かずに使う形は見ない
- **TS**（`.ts .tsx .mts .cts .js .jsx .mjs .cjs`、`.d.ts`・`.d.mts`・`.d.cts` と `deps.ts.exclude` に当たるファイルを除く）は、設定のある根の `node_modules/typescript` だけを `node` で呼び（下の階層の `node_modules` は使わない）、構文木から取る: `import … from`・`import "x"`・`export … from`・`import x = require()`・`import()`・`require()`・`typeof import("x")`。コメントと文字列の中は数えない。`obj.require()` は数えない。node は根を作業ディレクトリにし、`NODE_OPTIONS`・`NODE_PATH` など `NODE_` で始まる環境変数を外し、2 分の時間切れを付けて呼ぶ。出力に入力のファイルがちょうど揃っていなければ 2。要約に使った TypeScript の版を出す
- 読まない形（黙って通る）: `const r = require; r("x")`・`module.require()`・`createRequire(import.meta.url)("x")`・`require.resolve()`・`/// <reference path|types>`・JS の JSDoc の `import("x")` の型と `@import`・`jest.mock("x")`
- TS で読めないもの: 構文の誤り・コンパイラか `node` が無い・版が対応の外・時間切れは 2（ほかの検査の結果は出す）。`import()`・`require()` の指定を式で組み立てている（テンプレートに `${}` がある・変数を渡す）所は、そのファイルのその指定だけを注意に出して続ける（`deps.ts.exclude` にそのファイルを入れると注意は消える。`exclude` の変化は `diff --base` の緩めうる変更に出る）
- 構文の誤りかどうかは TypeScript の版で変わる（`.js` の `0644` は 5.9・6.0 では誤り、4.9 以前では通る。`<!--` のコメントはどの版でも誤り）。TS の検査の「決定的」は、コンパイラの版を固定した上での話
- TS の `deny` は、指定を書いたまま（`react`・`@app/ui`）と、相対の指定（`.`・`..`・`./`・`../`）をリポジトリの根からのパスに解いたもの（拡張子 `.js` などと `/index` を外した形も）の両方に当てる。ディレクトリは `web/ui/**` の形で書く。tsconfig の `paths` の別名（`@/ui/button`）は解かないので、別名も `deny` に書く。再エクスポートを通した間接の依存は TS では見ない（`transitive` は Go だけ）。`.vue`・`.svelte`・`.astro` は対象外
- 大文字小文字を分けないファイルシステム（macOS）では、TS の `../UI/button` のように名前の大文字小文字を変えた指定は `deny` に当たらない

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
    exclude: ["backend/cmd/wasm/**"]   # 読まないファイルの glob（diff --base の緩めうる変更に出る）
    rules:
      - from: ["example.com/app/internal/ledger/**"]     # import パスの glob
        deny: ["database/sql", "net/http", "example.com/app/internal/ledgerstore/**"]
        reason: エンジンは I/O を持たない
        transitive: false
  ts:
    exclude: ["web/src/domain/i18n.ts"]
    rules:
      - from: ["web/src/domain/**"]                     # ファイルの glob
        deny: ["react", "web/src/ui/**"]
        reason: 決まりの層は画面を知らない
pins:
  file: .mamori/pins.txt       # 既定
guards:
  - name: TestRecordIntoClosedYear      # go test -json の Test（サブテストは TestA/case）
    package: example.com/app/internal/ledgerstore   # 必ず書く（ほかのパッケージの同じ名前の試験で通さない）
    reason: 締めた年度は変えない
    component: engine          # contract で、この部品のファイルに出す
```

`reason`（理由）は依存の決まり・守りの試験の全部に要る。`.mamori.yaml` と表そのものは、持ち主の検査の対象外。

### 固定したファイルの表

`.mamori/pins.txt` は `sha256sum` と同じ形（`<sha256>  <パス>`。パスはリポジトリの中の整った相対パス）。足すのは `mamori pin` だけで、表にあって中身が違うファイルは足さない（書き換えを表の上書きで黙らせない）。ディレクトリを渡すと、その下の git が追うファイルだけを足す（設定と表そのものは足さない）。リポジトリの外を指すリンク・リンクになった表は断る。中身は流しながら sha256 を求める（大きいファイルも丸ごと読まない）。改行コードを変えても「書き換わった」になる（Windows の `core.autocrlf` に注意）。

### 守りの試験の入力

守りの試験の `package` は必ず書く。`--test-json` には、同じジョブ・同じコミットで流した `go test -json` の出力を渡す。mamori は入力がいつ・どのコミットのものかを見ない（流すのは呼ぶ側の受け持ち）。表を手で直したとき・行を消したときは、`mamori diff --base origin/develop` の出力を PR の文に貼る。

## 決めたこと

- **TS の import は、対象のリポジトリの TypeScript のコンパイラで読み、無ければ止める。** 0.1 の手書きの字句の読みは、正規表現の字句（`/^\/*/`）をコメントと読む・日本語の名前・テンプレートの `import()`・空白なしの import などを読めず、黙って通した。JS は正規表現と割り算の区別に構文の読みが要るので、字句の読みでは正しくできない。コンパイラは対象のリポジトリのものを使うので、mamori の依存（Go の標準と YAML）は増えない。代わりに、そのリポジトリのコードを走らせる（冒頭の注意）。コンパイラが無い機械で字句の読みに落とすと、また黙って通す道ができるので、読めないときは終了の番号 2 で止める。下の階層の `node_modules` を使わないのは、下に置いた別物で結果を変えさせないため
- 式で組み立てた TS の指定は 2 にせず注意にする。言語ごとの読み込み（`` import(`./locales/${l}.json`) ``）のようなふつうの書き方で、検査の全部を止めないため。注意を消すにはそのファイルを `deps.ts.exclude` に入れ、その変化は `diff --base` に出る
- `diff --base` は、守りを緩めうる変更があれば 1 で終わる。緩めてよいかは PR のマージで人が決める（CI で止め、人がわけを読んで通す）
- **依存の向きは自前で検査し、depguard の設定は生成しない。** depguard（golangci-lint）は「ファイルの glob → 使ってはいけない import と理由」を書けて Go の直の import には足りるが、(1) TS に当てられない、(2) 間接の依存を見ない、(3) `contract` が同じ表から決まりを引く必要があり、表を mamori と `.golangci.yml` の 2 か所に持つと食い違う、(4) golangci-lint の版と設定の形（v1・v2）に引きずられる。`go list -deps -json` は標準の道具だけで決定的に読めるので、表は `.mamori.yaml` の 1 か所に置く。depguard を使っている所は、そのまま併用してよい
- 持ち主が 2 つあるファイルは落とす（「先に書いた部品が勝つ」にすると、`contract` で出す決まりが並び順で変わる）。広い部品から狭い部品を外すのは `exclude` で書く
- 守りの試験の `package` は必須にした（ほかのパッケージ・ほかのリポジトリの出力の同じ名前の試験で通さない）
- guards は 1 回でも skip したら落とす（下のサブテストの skip、同じ名前の試験が 2 つのパッケージにあって片方だけ skip された場合も拾う）
- Go はビルドの条件に関係なく全部のファイルを読む。depguard も `go list` も、その機械のビルドの条件に入るファイルしか見ないので、`_windows.go`・タグ付きのファイルに足した import は、どの機械でも通ってしまう
- 依存は Go の標準と YAML の読み（`go.yaml.in/yaml/v3` v3.0.4。YAML の組織が保守している yaml.v3 の後継。`gopkg.in/yaml.v3` は保守が止まっている）だけ

## 試験

```sh
# TS を読む試験は、版を固定した TypeScript（internal/testutil/typescript。package-lock.json 付き）を使う。無ければ試験が落ちるので、先に入れる
npm ci --prefix internal/testutil/typescript
# 別の版で試すときは MAMORI_TEST_TYPESCRIPT=<node_modules/typescript の置き場>
go test ./...          # 単体の試験と、合成のリポジトリを一時ディレクトリに作る通しの試験（internal/cli/e2e_test.go）
golangci-lint run ./...
go test -json -count=1 ./... > /tmp/t.json && go run ./cmd/mamori check --strict --test-json /tmp/t.json   # mamori 自身の検査
```

実データは使わない。通しの試験は、Go のモジュール・TS・SQL を持つ合成のリポジトリを作り、決まりを破る変更（import・タグ・OS・cgo のファイルの import・試験のファイルの import・TS の読みにくい書き方の import・SQL の書き換えと消し・試験とサブテストの skip と改名・持ち主の無いファイル・検査の範囲の設定の変更・当たらない決まり）が全部落ちるか止まることを確かめる。
