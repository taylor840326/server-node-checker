// Command snc is the Server Node Checker CLI.
package main

import (
	"os"

	"github.com/taylor840326/server-node-checker/pkg/cli"
)

func main() {
	os.Exit(cli.Execute())
}
