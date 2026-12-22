package main

import (
	"os"

	"github.com/steipete/sonoscli/internal/cli"
)

func main() {
	os.Exit(cli.Execute())
}
