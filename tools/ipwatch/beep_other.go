//go:build !windows

package main

import (
	"fmt"
	"time"
)

func systemBeep() {
	fmt.Print("\a")
	time.Sleep(200 * time.Millisecond)
}
