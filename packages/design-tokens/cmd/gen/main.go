// Command gen writes the generated token files. Run it from the module
// root after editing tokens.json:
//
//	go run ./cmd/gen
package main

import (
	"log"
	"os"

	"github.com/jumpsre/ainm/packages/design-tokens/internal/gen"
)

func main() {
	data, err := os.ReadFile("tokens.json")
	if err != nil {
		log.Fatal(err)
	}
	t, err := gen.Parse(data)
	if err != nil {
		log.Fatal(err)
	}
	src, err := gen.RenderGo(t)
	if err != nil {
		log.Fatal(err)
	}
	if err := os.WriteFile("tokens/tokens_gen.go", src, 0o644); err != nil {
		log.Fatal(err)
	}
	if err := os.WriteFile("css/tokens.css", gen.RenderCSS(t), 0o644); err != nil {
		log.Fatal(err)
	}
}
