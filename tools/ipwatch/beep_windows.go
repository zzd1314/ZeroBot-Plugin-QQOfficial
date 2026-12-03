//go:build windows

package main

import "syscall"

var beepProc = syscall.NewLazyDLL("kernel32.dll").NewProc("Beep")

func systemBeep() {
	_, _, _ = beepProc.Call(1000, 200)
}
