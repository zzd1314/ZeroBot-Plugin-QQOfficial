package main

import "time"

// beep 连续响三声，避免一声被环境噪音盖过。
func beep() {
	for i := 0; i < 3; i++ {
		systemBeep()
		time.Sleep(120 * time.Millisecond)
	}
}
