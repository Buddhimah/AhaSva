package main

import (
	"ahasva/internal/image"
	"fmt"
	"os"
)

func main() {
	i, e := image.Build()
	if e == nil {
		e = i.Export("bin/worker.tar")
	}
	if e != nil {
		fmt.Fprintln(os.Stderr, e)
		os.Exit(1)
	}
	fmt.Println(i.Digest)
}
