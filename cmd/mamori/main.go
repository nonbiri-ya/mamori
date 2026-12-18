// mamori は、リポジトリの守り（依存の向き・固定したファイル・守りの試験・持ち主の表）を決定的に確かめる CLI。
package main

import (
	"os"

	"github.com/nonbiri-ya/mamori/internal/cli"
)

func main() {
	os.Exit(cli.Run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}
