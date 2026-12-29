package main

import (
	"fmt"
	"os"
)

func main() {
	if len(os.Args) < 2 || os.Args[1] != "run"{
		fmt.Fprintln(os.Stderr, "Usage: surge run [args]")
		os.Exit(2)
	}
}