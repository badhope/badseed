//go:build windows

package main

import (
	"os"

	"badseed.local/desktop/internal/winclient"
)

func main() {
	os.Exit(winclient.Run(os.Args[1:]))
}
