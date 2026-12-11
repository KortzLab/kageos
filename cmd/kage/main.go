// Command kage is the KageOS command line tool for status checks and recovery.
package main

import (
	"fmt"
	"os"

	"github.com/kageos/kageos/internal/version"
)

const usage = `usage: kage <command>

commands:
  version    print the version and exit
`

func main() {
	if len(os.Args) != 2 || os.Args[1] != "version" {
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
	fmt.Println("kage", version.Get())
}
