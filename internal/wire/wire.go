package wire

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
)

type Message struct {
	Type    string `json:"type"`
	ID      string `json:"id,omitempty"`
	Token   string `json:"token,omitempty"`
	Ticket  string `json:"ticket,omitempty"`
	Service string `json:"service,omitempty"`
	Target  string `json:"target,omitempty"`
	Error   string `json:"error,omitempty"`
}

func Random() string {
	b := make([]byte, 32)
	if _, e := rand.Read(b); e != nil {
		panic(e)
	}
	return hex.EncodeToString(b)
}
func Equal(a, b string) bool { return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1 }
func Write(w io.Writer, m Message) error {
	b, e := json.Marshal(m)
	if e != nil {
		return e
	}
	if len(b) > 8192 {
		return fmt.Errorf("frame too large")
	}
	var h [4]byte
	binary.BigEndian.PutUint32(h[:], uint32(len(b)))
	if e = writeAll(w, h[:]); e != nil {
		return e
	}
	return writeAll(w, b)
}
func writeAll(w io.Writer, b []byte) error {
	for len(b) > 0 {
		n, e := w.Write(b)
		if e != nil {
			return e
		}
		if n == 0 {
			return io.ErrShortWrite
		}
		b = b[n:]
	}
	return nil
}
func Read(r io.Reader) (Message, error) {
	var m Message
	var h [4]byte
	if _, e := io.ReadFull(r, h[:]); e != nil {
		return m, e
	}
	n := binary.BigEndian.Uint32(h[:])
	if n == 0 || n > 8192 {
		return m, fmt.Errorf("invalid frame size")
	}
	b := make([]byte, n)
	_, e := io.ReadFull(r, b)
	if e == nil {
		e = json.Unmarshal(b, &m)
	}
	return m, e
}
func UUID(s string) ([]byte, error) {
	b, e := hex.DecodeString(strings.ReplaceAll(s, "-", ""))
	if e != nil || len(b) != 16 {
		return nil, fmt.Errorf("invalid UUID")
	}
	return b, nil
}

// VLESS TCP requests are restricted to the internal tunnel destination.
func VLESSClient(c net.Conn, id string) error {
	b, e := UUID(id)
	if e != nil {
		return e
	}
	req := append([]byte{0}, b...)
	req = append(req, 0, 1, 0, 1, 2, 14)
	req = append(req, []byte("xfrpc.internal")...)
	if e = writeAll(c, req); e != nil {
		return e
	}
	var h [2]byte
	if _, e = io.ReadFull(c, h[:]); e != nil {
		return e
	}
	if h[0] != 0 {
		return fmt.Errorf("unsupported VLESS version")
	}
	_, e = io.CopyN(io.Discard, c, int64(h[1]))
	return e
}
func VLESSServer(c net.Conn, id string) error {
	want, e := UUID(id)
	if e != nil {
		return e
	}
	var h [18]byte
	if _, e = io.ReadFull(c, h[:]); e != nil {
		return e
	}
	if h[0] != 0 || !Equal(string(h[1:17]), string(want)) {
		return fmt.Errorf("VLESS authentication failed")
	}
	if _, e = io.CopyN(io.Discard, c, int64(h[17])); e != nil {
		return e
	}
	var a [5]byte
	if _, e = io.ReadFull(c, a[:]); e != nil {
		return e
	}
	if a[0] != 1 || a[1] != 0 || a[2] != 1 || a[3] != 2 || a[4] != 14 {
		return fmt.Errorf("destination denied")
	}
	d := make([]byte, 14)
	if _, e = io.ReadFull(c, d); e != nil {
		return e
	}
	if string(d) != "xfrpc.internal" {
		return fmt.Errorf("destination denied")
	}
	return writeAll(c, []byte{0, 0})
}
func SOCKS(c net.Conn, dest string) error {
	if e := writeAll(c, []byte{5, 1, 0}); e != nil {
		return e
	}
	var h [2]byte
	if _, e := io.ReadFull(c, h[:]); e != nil {
		return e
	}
	if h != [2]byte{5, 0} {
		return fmt.Errorf("SOCKS authentication unsupported")
	}
	host, p, e := net.SplitHostPort(dest)
	if e != nil {
		return e
	}
	port, e := strconv.Atoi(p)
	if e != nil || port < 1 || port > 65535 || len(host) > 255 {
		return fmt.Errorf("invalid SOCKS destination")
	}
	b := []byte{5, 1, 0, 3, byte(len(host))}
	b = append(b, host...)
	b = append(b, byte(port>>8), byte(port))
	if e = writeAll(c, b); e != nil {
		return e
	}
	var reply [4]byte
	if _, e = io.ReadFull(c, reply[:]); e != nil {
		return e
	}
	if reply[0] != 5 || reply[1] != 0 {
		return fmt.Errorf("SOCKS connect failed: %d", reply[1])
	}
	n := 0
	switch reply[3] {
	case 1:
		n = 4
	case 4:
		n = 16
	case 3:
		var l [1]byte
		if _, e = io.ReadFull(c, l[:]); e != nil {
			return e
		}
		n = int(l[0])
	default:
		return fmt.Errorf("invalid SOCKS address")
	}
	_, e = io.CopyN(io.Discard, c, int64(n+2))
	return e
}
func Bridge(a, b net.Conn) {
	defer a.Close()
	defer b.Close()
	done := make(chan struct{})
	copyStream := func(dst, src net.Conn) {
		if _, e := io.Copy(dst, src); e != nil {
			a.Close()
			b.Close()
			return
		}
		if c, ok := dst.(interface{ CloseWrite() error }); ok {
			if c.CloseWrite() != nil {
				a.Close()
				b.Close()
			}
		} else {
			dst.Close()
		}
	}
	go func() {
		copyStream(a, b)
		close(done)
	}()
	copyStream(b, a)
	<-done
}
