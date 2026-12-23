package main

import (
	"os"

	"dotkit/internal/cli"
)

func main() {
	app := &cli.App{
		Stdin:  os.Stdin,
		Stdout: os.Stdout,
		Stderr: os.Stderr,
	}
	os.Exit(app.Run(os.Args[1:]))
}
