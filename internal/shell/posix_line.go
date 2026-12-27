package shell

import (
	"bytes"
	"unicode/utf8"

	"github.com/mattn/go-runewidth"
	"github.com/tuxbuddy/ai-agent/internal/platform"
)

// Only buffer a possible AI prefix and the intercepted command. Once the
// prefix diverges, let the PTY handle input, echo and readline until Enter.
type posixLine struct {
	buf         []byte
	passthrough bool
	intercept   bool
}

func (l *posixLine) route(ch byte) (pty []byte, echo, command string) {
	end := ch == '\r' || ch == '\n'
	if l.passthrough {
		if end || ch == 3 || ch == 21 {
			*l = posixLine{}
		}
		return []byte{ch}, "", ""
	}
	if ch == 3 || ch == 21 {
		*l = posixLine{}
		return []byte{ch}, "\r\033[K", ""
	}
	if end {
		if l.intercept || string(l.buf) == platform.BinaryName {
			cmd := string(l.buf)
			*l = posixLine{}
			return nil, "\r\033[K", cmd
		}
		send := append(l.buf, ch)
		*l = posixLine{}
		return send, "", ""
	}
	if (ch == 127 || ch == 8) && len(l.buf) > 0 {
		r, size := utf8.DecodeLastRune(l.buf)
		l.buf = l.buf[:len(l.buf)-size]
		if l.intercept {
			if len(l.buf) == 0 {
				l.intercept = false
			}
			for i := 0; i < runewidth.RuneWidth(r); i++ {
				echo += "\b \b"
			}
		}
		return nil, echo, ""
	}
	if l.intercept {
		if ch < 32 {
			return nil, "", ""
		}
		l.buf = append(l.buf, ch)
		return nil, string([]byte{ch}), ""
	}
	l.buf = append(l.buf, ch)
	prefix := []byte(platform.BinaryName + " ")
	if ch == ':' && len(l.buf) == 1 || bytes.Equal(l.buf, prefix) {
		l.intercept = true
		return nil, string(l.buf), ""
	}
	if bytes.HasPrefix(prefix, l.buf) {
		return nil, "", ""
	}
	send := l.buf
	*l = posixLine{passthrough: true}
	return send, "", ""
}
