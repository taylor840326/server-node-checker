// Command snc is the Server Node Checker CLI.
package main

import (
	"os"

	"github.com/taylor840326/server-node-checker/pkg/cli"

	// Built-in plugins.
	_ "github.com/taylor840326/server-node-checker/plugins/connectivity"
	_ "github.com/taylor840326/server-node-checker/plugins/cpu"
	_ "github.com/taylor840326/server-node-checker/plugins/memory"
)

func main() {
	os.Exit(cli.Execute())
}
