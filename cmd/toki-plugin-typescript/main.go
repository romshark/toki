// Command toki-plugin-typescript is the Toki plugin of TypeScript, which toki runs
// for a plugin named typescript in toki.yml.
package main

import (
	"fmt"
	"os"

	"github.com/romshark/toki/internal/plugins/typescript"
	"github.com/romshark/toki/plugin"
)

func main() {
	if err := plugin.Serve(&typescript.Server{Stderr: os.Stderr}); err != nil {
		_, _ = fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
