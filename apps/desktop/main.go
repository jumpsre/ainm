// Command desktop is the AI Network Manager desktop client: the real core
// (packages/clientcore) behind the interface of internal/ui, assembled by
// internal/shell (docs/plan/M3d-plan.md).
package main

import (
	"embed"
	"io/fs"
	"os"

	_ "github.com/egoist/mygo/locales/zh-Hans" // MyGo's own widget strings

	"github.com/jumpsre/ainm/apps/desktop/internal/shell"
)

// licenses are the license texts shipped with the program
// (resources/licenses, also copied next to it by packaging).
//
//go:embed resources/licenses/*.txt
var licenses embed.FS

func main() {
	os.Exit(shell.Run(os.Args, shell.Assets{Licenses: readLicenses()}))
}

func readLicenses() map[string]string {
	out := map[string]string{}
	entries, _ := fs.Glob(licenses, "resources/licenses/*.txt")
	for _, name := range entries {
		data, err := licenses.ReadFile(name)
		if err == nil {
			out[name[len("resources/licenses/"):]] = string(data)
		}
	}
	return out
}
