// mamori が node で流す。対象のリポジトリの TypeScript のコンパイラで構文木を作り、import の指定を取る。
// 入力（標準入力の JSON）: {"ts": "<typescript のディレクトリ>", "files": [{"abs": "...", "rel": "..."}]}
// 出力（標準出力の JSON）: [{"rel": "...", "imports": [{"spec": "...", "line": 1}], "unreadable": [{"line": 1, "kind": "syntax|computed", "reason": "..."}]}]
"use strict";
// 誤りは頭の 1 行だけを標準エラーに出す（mamori が文に入れる）
try {
  const fs = require("fs");
  const input = JSON.parse(fs.readFileSync(0, "utf8"));
  const ts = require(input.ts);

  const kinds = {
    ".tsx": ts.ScriptKind.TSX,
    ".jsx": ts.ScriptKind.JSX,
    ".js": ts.ScriptKind.JS,
    ".mjs": ts.ScriptKind.JS,
    ".cjs": ts.ScriptKind.JS,
  };

  const out = [];
  for (const f of input.files) {
    const text = fs.readFileSync(f.abs, "utf8");
    const dot = f.abs.lastIndexOf(".");
    const kind = kinds[f.abs.slice(dot)] ?? ts.ScriptKind.TS;
    const sf = ts.createSourceFile(f.abs, text, ts.ScriptTarget.Latest, true, kind);
    const res = { rel: f.rel, imports: [], unreadable: [] };
    const lineOf = (pos) => sf.getLineAndCharacterOfPosition(pos).line + 1;

    // 構文の誤りがあると、読めなかった所の import が欠けうる。parseDiagnostics は公開の API でないので、無い版では止める
    if (!Array.isArray(sf.parseDiagnostics)) {
      throw new Error("この TypeScript には parseDiagnostics が無い（構文の誤りを確かめられない）");
    }
    for (const d of sf.parseDiagnostics) {
      res.unreadable.push({ line: lineOf(d.start || 0), kind: "syntax", reason: "構文の誤り: " + ts.flattenDiagnosticMessageText(d.messageText, " ") });
    }
    const literal = (n) => (n && (ts.isStringLiteral(n) || ts.isNoSubstitutionTemplateLiteral(n)) ? n.text : undefined);
    const add = (arg, node, what) => {
      const spec = literal(arg);
      if (spec === undefined) {
        res.unreadable.push({ line: lineOf(node.getStart(sf)), kind: "computed", reason: what + " の指定が文字列の字句でない（式で組み立てている）" });
      } else {
        res.imports.push({ spec, line: lineOf(arg.getStart(sf)) });
      }
    };
    const visit = (n) => {
      if ((ts.isImportDeclaration(n) || ts.isExportDeclaration(n)) && n.moduleSpecifier) {
        add(n.moduleSpecifier, n, ts.isImportDeclaration(n) ? "import" : "export … from");
      } else if (ts.isImportEqualsDeclaration(n) && ts.isExternalModuleReference(n.moduleReference)) {
        add(n.moduleReference.expression, n, "import = require");
      } else if (ts.isCallExpression(n)) {
        if (n.expression.kind === ts.SyntaxKind.ImportKeyword) {
          add(n.arguments[0], n, "import()");
        } else if (ts.isIdentifier(n.expression) && n.expression.text === "require") {
          add(n.arguments[0], n, "require()");
        }
      } else if (ts.isImportTypeNode(n) && ts.isLiteralTypeNode(n.argument)) {
        add(n.argument.literal, n, "import 型");
      }
      ts.forEachChild(n, visit);
    };
    visit(sf);
    out.push(res);
  }
  process.stdout.write(JSON.stringify(out));
} catch (e) {
  process.stderr.write(String(e && e.message ? e.message : e).split("\n")[0] + "\n");
  process.exit(1);
}
