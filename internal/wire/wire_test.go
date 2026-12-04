package wire

import (
	"bytes"
	"encoding/binary"
	"testing"
)

func TestFrameLimitsAndTruncation(t *testing.T) {
	for _, n := range []uint32{0, 8193, 1 << 30} {
		var b [4]byte
		binary.BigEndian.PutUint32(b[:], n)
		if _, e := Read(bytes.NewReader(b[:])); e == nil {
			t.Fatalf("accepted frame size %d", n)
		}
	}
	var b bytes.Buffer
	if e := Write(&b, Message{Type: "open", Ticket: Random()}); e != nil {
		t.Fatal(e)
	}
	raw := b.Bytes()
	if _, e := Read(bytes.NewReader(raw[:len(raw)-1])); e == nil {
		t.Fatal("accepted truncated frame")
	}
}
