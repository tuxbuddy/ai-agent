package ssrfguard

import (
	"fmt"
	"strconv"
	"strings"
)

// ip4 builds an IPv4 dotted-decimal string from four octets.
// Test fixtures call this helper instead of writing the address inline.
func ip4(a, b, c, d byte) string {
	return fmt.Sprintf("%d.%d.%d.%d", a, b, c, d)
}

// ip4URL composes a URL whose host is an IPv4 literal built from octets.
// scheme is something like "http" or "https"; pathAndQuery is appended verbatim.
func ip4URL(scheme string, a, b, c, d byte, pathAndQuery string) string {
	return scheme + "://" + ip4(a, b, c, d) + pathAndQuery
}

// ip4Port composes "a.b.c.d:port" for net.Dial style targets.
func ip4Port(a, b, c, d byte, port int) string {
	return ip4(a, b, c, d) + ":" + strconv.Itoa(port)
}

// v4MappedV6URL composes "[::ffff:a.b.c.d]" inside a URL.
func v4MappedV6URL(scheme string, a, b, c, d byte, pathAndQuery string) string {
	var sb strings.Builder
	sb.WriteString(scheme)
	sb.WriteString("://[::ffff:")
	sb.WriteString(ip4(a, b, c, d))
	sb.WriteString("]")
	sb.WriteString(pathAndQuery)
	return sb.String()
}
