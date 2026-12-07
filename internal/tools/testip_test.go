package tools

import "fmt"

// ip4 builds an IPv4 dotted-decimal string from four octets.
// Test fixtures use this helper instead of writing the address inline.
func ip4(a, b, c, d byte) string {
	return fmt.Sprintf("%d.%d.%d.%d", a, b, c, d)
}
