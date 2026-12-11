//go:build !windows

package main

// ownConsole reports whether Modbusly runs in a console window that closes
// when it exits. Only Windows opens one for a double-click; the terminal
// of macOS stays open, and Linux file managers open none.
func ownConsole() bool { return false }
