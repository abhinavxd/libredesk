package antivirus

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"io"
	"net"
	"strings"
	"testing"
	"time"
)

// eicar is the standard antivirus test file.
const eicar = `X5O!P%@AP[4\PZX54(P^)7CC)7}$EICAR-STANDARD-ANTIVIRUS-TEST-FILE!$H+H*`

// fakeClamd answers PING and INSTREAM like clamd, flagging the EICAR file. Streams over
// maxStream bytes get clamd's size limit error.
func fakeClamd(t *testing.T, maxStream int) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go serveClamd(conn, maxStream)
		}
	}()
	return ln.Addr().String()
}

func serveClamd(conn net.Conn, maxStream int) {
	defer conn.Close()
	r := bufio.NewReader(conn)
	cmd, err := r.ReadString(0)
	if err != nil {
		return
	}
	switch strings.TrimSuffix(cmd, "\x00") {
	case "zPING":
		conn.Write([]byte("PONG\x00"))
	case "zINSTREAM":
		var data bytes.Buffer
		for {
			var size [4]byte
			if _, err := io.ReadFull(r, size[:]); err != nil {
				return
			}
			n := binary.BigEndian.Uint32(size[:])
			if n == 0 {
				break
			}
			if _, err := io.CopyN(&data, r, int64(n)); err != nil {
				return
			}
			if data.Len() > maxStream {
				conn.Write([]byte("INSTREAM size limit exceeded. ERROR\x00"))
				return
			}
		}
		if bytes.Contains(data.Bytes(), []byte(eicar)) {
			conn.Write([]byte("stream: Win.Test.EICAR_HDB-1 FOUND\x00"))
			return
		}
		conn.Write([]byte("stream: OK\x00"))
	}
}

func TestClamAVScan(t *testing.T) {
	c, err := New("tcp://"+fakeClamd(t, 1<<20), 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := c.Ping(ctx); err != nil {
		t.Fatalf("ping: %v", err)
	}

	res, err := c.Scan(ctx, strings.NewReader("factura de marzo"))
	if err != nil || res.Infected {
		t.Fatalf("clean file: %+v %v", res, err)
	}
	// Large enough to need several chunks, with the test string across a chunk boundary.
	big := strings.Repeat("a", chunkSize-10) + eicar + strings.Repeat("b", 1000)
	res, err = c.Scan(ctx, strings.NewReader(big))
	if err != nil || !res.Infected || res.Signature != "Win.Test.EICAR_HDB-1" {
		t.Fatalf("infected file: %+v %v", res, err)
	}
}

func TestClamAVErrors(t *testing.T) {
	c, err := New(fakeClamd(t, 100), 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Scan(context.Background(), strings.NewReader(strings.Repeat("x", 4096))); err == nil || !strings.Contains(err.Error(), "size limit") {
		t.Fatalf("a file over clamd's limit should fail the scan: %v", err)
	}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	ln.Close()
	down, _ := New(addr, time.Second)
	if _, err := down.Scan(context.Background(), strings.NewReader("x")); err == nil {
		t.Fatal("an unreachable clamd should fail the scan")
	}
	if _, err := New("", 0); err == nil {
		t.Fatal("an empty address should be refused")
	}
}

func TestParseReply(t *testing.T) {
	for reply, want := range map[string]Result{
		"stream: OK":                    {},
		"stream: Eicar-Signature FOUND": {Infected: true, Signature: "Eicar-Signature"},
	} {
		got, err := parseReply(reply)
		if err != nil || got != want {
			t.Errorf("parseReply(%q) = %+v, %v", reply, got, err)
		}
	}
	if _, err := parseReply("garbage"); err == nil {
		t.Error("an unknown reply should be an error")
	}
}
