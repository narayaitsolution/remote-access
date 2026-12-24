// Package rdesk is the remote desktop of Remote Terminal: the host side
// (screen capture, input, file access) and the pieces the viewer needs.
//
// Transport: the host runs a small SSH server (password login, no shell).
// A viewer opens one "rt-desktop" channel for screen, input and clipboard, and
// an ordinary "sftp" subsystem on a second connection for files, so a big
// transfer does not delay the screen.
package rdesk

import (
	"bufio"
	"encoding/binary"
	"fmt"
	"io"
	"sync"
)

const (
	// DefaultPort is the TCP port of the host and the UDP port for discovery.
	DefaultPort = 47620
	// ChannelType is the SSH channel that carries the desktop.
	ChannelType = "rt-desktop"
)

// Message types. On the wire: uint32 length, one type byte, payload.
const (
	// Host to viewer.
	MsgHello     = 1 // JSON Hello; also sent again when the displays change
	MsgFrame     = 2 // see session.send
	MsgCursor    = 3 // CSS cursor name
	MsgClipboard = 4 // UTF-8 text; used in both directions
	MsgNotice    = 5 // text to show over the screen; empty = clear
	MsgBye       = 6 // the host ended the session; do not reconnect
	// Viewer to host.
	MsgAck     = 16 // uint32 sequence number of a frame that is on the screen
	MsgInput   = 17 // JSON Input
	MsgDisplay = 18 // one byte: display to show
	MsgPause   = 19 // one byte: 1 = the viewer is hidden, stop sending
	MsgScreen  = 20 // uint16 width and height of the viewer's screen: use this resolution
)

const maxMessage = 64 << 20

// Hello describes the host.
type Hello struct {
	Name     string    `json:"name"`
	OS       string    `json:"os"`
	Displays []Display `json:"displays"`
	Current  int       `json:"current"`
}

// Input is one mouse or keyboard event.
type Input struct {
	T    string  `json:"t"` // "m" move, "b" button, "w" wheel, "k" key
	X    float64 `json:"x"` // m: 0..1 of the display; w: horizontal, 120 = one notch
	Y    float64 `json:"y"`
	B    int     `json:"b"` // 0 left, 1 middle, 2 right, 3 back, 4 forward
	Down bool    `json:"d"`
	Code string  `json:"c"` // KeyboardEvent.code: the physical key
}

// Conn reads and writes messages. Writes may come from several goroutines.
type Conn struct {
	r  *bufio.Reader
	w  io.Writer
	mu sync.Mutex
}

func NewConn(rw io.ReadWriter) *Conn {
	return &Conn{r: bufio.NewReaderSize(rw, 64<<10), w: rw}
}

// Write sends one message; the payload may be given in parts.
func (c *Conn) Write(typ byte, parts ...[]byte) error {
	n := 1
	for _, p := range parts {
		n += len(p)
	}
	buf := make([]byte, 4, 4+n)
	binary.BigEndian.PutUint32(buf, uint32(n))
	buf = append(buf, typ)
	for _, p := range parts {
		buf = append(buf, p...)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	_, err := c.w.Write(buf)
	return err
}

// Read returns the next message, type byte first.
func (c *Conn) Read() ([]byte, error) {
	var hd [4]byte
	if _, err := io.ReadFull(c.r, hd[:]); err != nil {
		return nil, err
	}
	n := binary.BigEndian.Uint32(hd[:])
	if n == 0 || n > maxMessage {
		return nil, fmt.Errorf("bad message length %d", n)
	}
	msg := make([]byte, n)
	_, err := io.ReadFull(c.r, msg)
	return msg, err
}
