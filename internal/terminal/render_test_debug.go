//go:build ignore

package terminal

import "fmt"

func DebugRender() {
	emu := NewTerminalEmulator(80, 24)
	emu.Write([]byte("\x1b[31mHello\x1b[0m \x1b[32mWorld\x1b[0m Normal"))
	
	content := emu.RenderWithCursor()
	fmt.Printf("Raw: %q\n", content)
	fmt.Println("---")
	fmt.Println(content)
}
