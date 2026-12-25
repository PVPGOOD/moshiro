package probe

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"time"
)

// peekConn replays already-peeked header bytes before reading from the underlying conn.
type peekConn struct {
	net.Conn
	prefix []byte
}

func (c *peekConn) Read(p []byte) (int, error) {
	if len(c.prefix) > 0 {
		n := copy(p, c.prefix)
		c.prefix = c.prefix[n:]
		return n, nil
	}
	return c.Conn.Read(p)
}

// handleRawStream implements the lightweight token-authenticated transport protocol shared
// by TCP (after "MSHP" magic), TLS (TCP+TLS 1.3), and QUIC (ALPN "moshiro-quic"):
//
//	AUTH <token>\n         -> OK\n | ERR\n
//	PING\n                 -> PONG\n
//	PING <n>\n + <n>B      -> PONG <n>\n + <n>B   (0 <= n <= 1200)
//	DOWN <bytes>\n         -> OK <bytes>\n + <bytes> payload
//	UP <bytes>\n + payload -> OK <bytes>\n
//	QUIT\n                 -> closes stream
func (s *Server) handleRawStream(rw io.ReadWriter, setDeadline func(time.Time) error, onAuthed func()) {
	if setDeadline != nil {
		_ = setDeadline(time.Now().Add(30 * time.Second))
	}
	br := bufio.NewReaderSize(rw, 32*1024)
	authLine, err := br.ReadString('\n')
	if err != nil {
		return
	}
	fields := strings.Fields(authLine)
	if len(fields) != 2 || fields[0] != "AUTH" {
		_, _ = io.WriteString(rw, "ERR\n")
		return
	}
	grant, ok := s.checkToken(fields[1])
	if !ok {
		_, _ = io.WriteString(rw, "ERR\n")
		return
	}
	if onAuthed != nil {
		onAuthed()
	}
	if _, err := io.WriteString(rw, "OK\n"); err != nil {
		return
	}

	chunk := sharedProbePayload()
	var echoBuf [1200]byte

	for {
		if setDeadline != nil {
			_ = setDeadline(time.Now().Add(90 * time.Second))
		}
		line, err := br.ReadString('\n')
		if err != nil {
			return
		}
		parts := strings.Fields(line)
		if len(parts) == 0 {
			continue
		}
		switch parts[0] {
		case "PING":
			if len(parts) >= 2 {
				n, perr := strconv.Atoi(parts[1])
				if perr != nil || n < 0 || n > len(echoBuf) {
					_, _ = io.WriteString(rw, "ERR\n")
					return
				}
				if n > 0 {
					if _, err := io.ReadFull(br, echoBuf[:n]); err != nil {
						return
					}
				}
				if _, err := fmt.Fprintf(rw, "PONG %d\n", n); err != nil {
					return
				}
				if n > 0 {
					if _, err := rw.Write(echoBuf[:n]); err != nil {
						return
					}
				}
			} else {
				if _, err := io.WriteString(rw, "PONG\n"); err != nil {
					return
				}
			}
		case "DOWN":
			var reqBytes int64 = 2 * 1024 * 1024
			if len(parts) >= 2 {
				if v, err := strconv.ParseInt(parts[1], 10, 64); err == nil && v > 0 {
					reqBytes = v
				}
			}
			if reqBytes > grant.maxBytes {
				reqBytes = grant.maxBytes
			}
			if _, err := fmt.Fprintf(rw, "OK %d\n", reqBytes); err != nil {
				return
			}
			var written int64
			for written < reqBytes {
				n := int64(len(chunk))
				if rem := reqBytes - written; rem < n {
					n = rem
				}
				nw, werr := rw.Write(chunk[:n])
				written += int64(nw)
				if werr != nil {
					return
				}
			}
		case "UP":
			var reqBytes int64
			if len(parts) >= 2 {
				reqBytes, _ = strconv.ParseInt(parts[1], 10, 64)
			}
			if reqBytes < 0 || reqBytes > grant.maxBytes {
				_, _ = io.WriteString(rw, "ERR\n")
				return
			}
			n, rerr := io.CopyN(io.Discard, br, reqBytes)
			if rerr != nil {
				return
			}
			if _, err := fmt.Fprintf(rw, "OK %d\n", n); err != nil {
				return
			}
		case "QUIT":
			return
		default:
			_, _ = io.WriteString(rw, "ERR\n")
			return
		}
	}
}

// BuildPMTUPacket builds a non-QUIC UDP packet for DF PMTU probing of exact payloadLen bytes.
func BuildPMTUPacket(seq uint32, payloadLen int) []byte {
	if payloadLen < 8 {
		payloadLen = 8
	}
	buf := make([]byte, payloadLen)
	copy(buf[:4], PMTUReqMagic[:])
	binary.BigEndian.PutUint32(buf[4:8], seq)
	return buf
}

// ParsePMTUAck parses a 10-byte PMTU ack returned by the peer probe server.
func ParsePMTUAck(buf []byte) (seq uint32, echoedLen int, ok bool) {
	if len(buf) < 10 || !bytes.Equal(buf[:4], PMTUAckMagic[:]) {
		return 0, 0, false
	}
	return binary.BigEndian.Uint32(buf[4:8]), int(binary.BigEndian.Uint16(buf[8:10])), true
}

// BuildDatagramPing creates a QUIC unreliable datagram probe packet (magic + seq + padding).
func BuildDatagramPing(seq uint32, payloadLen int) []byte {
	if payloadLen < 16 {
		payloadLen = 16
	}
	if payloadLen > 1200 {
		payloadLen = 1200
	}
	buf := make([]byte, payloadLen)
	copy(buf[:4], DatagramReqMagic[:])
	binary.BigEndian.PutUint32(buf[4:8], seq)
	return buf
}

// ParseDatagramAck parses a QUIC datagram echo returned by the peer server.
func ParseDatagramAck(buf []byte) (seq uint32, ok bool) {
	if len(buf) < 8 || !bytes.Equal(buf[:4], DatagramAckMagic[:]) {
		return 0, false
	}
	return binary.BigEndian.Uint32(buf[4:8]), true
}
