package main

import (
	"log"
	"os"
	"runtime"
)

func main() {
	runtime.LockOSThread()
	log.SetFlags(log.LstdFlags)

	app := newApp()
	os.Exit(app.application.Run(os.Args))
}
