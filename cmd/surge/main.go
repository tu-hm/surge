package main

import "os"

func main() {
	if len(os.Args) < 2 || os.Args[1] != "run"{
		fmt.FPrintln(os.Stderr, "Usage: surge run [args]")
		os.Exit(2)
	}
}