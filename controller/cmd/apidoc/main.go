// apidoc 根据 pkg/api/spec 生成接口文档与前端 action 清单。
//
//	go run ./cmd/apidoc -o ../docs/api.md -ts ../web/src/api/actions.gen.ts
package main

import (
	"flag"
	"fmt"
	"os"

	"github.com/Mr-LvGJ/stander/pkg/api/spec"
)

func main() {
	md := flag.String("o", "", "Markdown 文档输出路径，为空时写到 stdout")
	ts := flag.String("ts", "", "TypeScript action 清单输出路径，可选")
	flag.Parse()
	if *md == "" {
		fmt.Print(spec.Markdown())
	} else {
		write(*md, spec.Markdown())
	}
	if *ts != "" {
		write(*ts, spec.TypeScript())
	}
}

func write(path, content string) {
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
