// Package antivirus scans files with ClamAV through clamd's INSTREAM command, so no ClamAV
// library or binary is needed in the app: only a reachable clamd (for example the clamav/clamav
// container).
package antivirus

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"time"

	"github.com/abhinavxd/libredesk/internal/metrics"
)

const (
	// chunkSize is how much of the file goes in each INSTREAM chunk.
	chunkSize = 64 << 10
	// defaultTimeout bounds one scan, connection included.
	defaultTimeout = 30 * time.Second
)

var scans = metrics.Default.NewCounter("libredesk_antivirus_scans_total",
	"Files scanned for viruses, by result (clean, infected, error).", "result")

// Result is the verdict on one file.
type Result struct {
	Infected bool
	// Signature names what was found, e.g. "Win.Test.EICAR_HDB-1".
	Signature string
}

// ClamAV talks to a clamd daemon.
type ClamAV struct {
	network string
	address string
	timeout time.Duration
}

// New returns a client for clamd at address: "host:port" or "tcp://host:port" for TCP,
// "unix:///path/clamd.sock" for a Unix socket. A timeout of 0 means 30 seconds.
func New(address string, timeout time.Duration) (*ClamAV, error) {
	network := "tcp"
	switch {
	case strings.HasPrefix(address, "unix://"):
		network, address = "unix", strings.TrimPrefix(address, "unix://")
	case strings.HasPrefix(address, "tcp://"):
		address = strings.TrimPrefix(address, "tcp://")
	}
	if address == "" {
		return nil, errors.New("antivirus: empty clamd address")
	}
	if timeout <= 0 {
		timeout = defaultTimeout
	}
	return &ClamAV{network: network, address: address, timeout: timeout}, nil
}

func (c *ClamAV) dial(ctx context.Context) (net.Conn, error) {
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	var d net.Dialer
	conn, err := d.DialContext(ctx, c.network, c.address)
	if err != nil {
		return nil, fmt.Errorf("antivirus: connecting to clamd: %w", err)
	}
	_ = conn.SetDeadline(time.Now().Add(c.timeout))
	return conn, nil
}

// Ping checks that clamd answers.
func (c *ClamAV) Ping(ctx context.Context) error {
	conn, err := c.dial(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	if _, err := conn.Write([]byte("zPING\x00")); err != nil {
		return fmt.Errorf("antivirus: ping: %w", err)
	}
	reply, err := readReply(conn)
	if err != nil {
		return fmt.Errorf("antivirus: ping: %w", err)
	}
	if reply != "PONG" {
		return fmt.Errorf("antivirus: unexpected ping reply %q", reply)
	}
	return nil
}

// Scan streams r to clamd and returns its verdict. An error means the file could not be
// scanned (clamd down, too large for its StreamMaxLength, timeout); it is not a verdict.
func (c *ClamAV) Scan(ctx context.Context, r io.Reader) (Result, error) {
	res, err := c.scan(ctx, r)
	switch {
	case err != nil:
		scans.Inc("error")
	case res.Infected:
		scans.Inc("infected")
	default:
		scans.Inc("clean")
	}
	return res, err
}

func (c *ClamAV) scan(ctx context.Context, r io.Reader) (Result, error) {
	conn, err := c.dial(ctx)
	if err != nil {
		return Result{}, err
	}
	defer conn.Close()

	w := bufio.NewWriterSize(conn, chunkSize+4)
	if _, err := w.WriteString("zINSTREAM\x00"); err != nil {
		return Result{}, fmt.Errorf("antivirus: %w", err)
	}
	buf := make([]byte, chunkSize)
	var size [4]byte
	for {
		n, rerr := r.Read(buf)
		if n > 0 {
			binary.BigEndian.PutUint32(size[:], uint32(n))
			if _, err := w.Write(size[:]); err != nil {
				return Result{}, fmt.Errorf("antivirus: sending file: %w", err)
			}
			if _, err := w.Write(buf[:n]); err != nil {
				return Result{}, fmt.Errorf("antivirus: sending file: %w", err)
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			return Result{}, fmt.Errorf("antivirus: reading file: %w", rerr)
		}
	}
	// A zero-length chunk ends the stream.
	if _, err := w.Write([]byte{0, 0, 0, 0}); err != nil {
		return Result{}, fmt.Errorf("antivirus: sending file: %w", err)
	}
	if err := w.Flush(); err != nil {
		// clamd closes the connection when the stream passes StreamMaxLength; its reply says so.
		if reply, rerr := readReply(conn); rerr == nil && reply != "" {
			return parseReply(reply)
		}
		return Result{}, fmt.Errorf("antivirus: sending file: %w", err)
	}
	reply, err := readReply(conn)
	if err != nil {
		return Result{}, fmt.Errorf("antivirus: reading verdict: %w", err)
	}
	return parseReply(reply)
}

// readReply reads one NUL-terminated reply.
func readReply(conn net.Conn) (string, error) {
	reply, err := bufio.NewReader(conn).ReadBytes(0)
	if err != nil && (!errors.Is(err, io.EOF) || len(reply) == 0) {
		return "", err
	}
	return string(bytes.TrimSpace(bytes.TrimRight(reply, "\x00"))), nil
}

// parseReply reads "stream: OK", "stream: <signature> FOUND" or "<message> ERROR".
func parseReply(reply string) (Result, error) {
	msg := strings.TrimSpace(strings.TrimPrefix(reply, "stream:"))
	switch {
	case msg == "OK":
		return Result{}, nil
	case strings.HasSuffix(msg, " FOUND"):
		return Result{Infected: true, Signature: strings.TrimSpace(strings.TrimSuffix(msg, " FOUND"))}, nil
	case strings.HasSuffix(msg, " ERROR"):
		return Result{}, fmt.Errorf("antivirus: clamd: %s", strings.TrimSuffix(msg, " ERROR"))
	default:
		return Result{}, fmt.Errorf("antivirus: unexpected clamd reply %q", reply)
	}
}
