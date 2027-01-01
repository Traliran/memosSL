// SPDX-License-Identifier: GPL-3.0-or-later
// Copyright (C) 2026 Traliran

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
