//go:build !windows

package main

import "fmt"

func main() {
	fmt.Println("Badseed Desktop for Windows 请在 Windows 上运行或用 GOOS=windows GOARCH=amd64 CGO_ENABLED=0 构建。")
}
