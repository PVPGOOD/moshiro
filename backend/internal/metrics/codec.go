package metrics

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"errors"
	"io"
	"math"
)

const (
	chunkVersion = 1

	CodecRaw  uint8 = 0
	CodecZlib uint8 = 1
	// CodecZstd is reserved for optional future zstd support without changing blob headers.
	CodecZstd uint8 = 2
)

var (
	magicTelemetry = [3]byte{'M', 'T', 'C'}
	magicProc      = [3]byte{'M', 'P', 'C'}

	ErrCorruptChunk = errors.New("corrupt compressed metrics chunk")
	ErrUnsupported  = errors.New("unsupported chunk codec or version")
)

func compressPayload(raw []byte, codec uint8) ([]byte, error) {
	if codec == CodecRaw {
		return raw, nil
	}
	if codec != CodecZlib {
		return nil, ErrUnsupported
	}
	var buf bytes.Buffer
	zw, err := zlib.NewWriterLevel(&buf, zlib.DefaultCompression)
	if err != nil {
		return nil, err
	}
	if _, err := zw.Write(raw); err != nil {
		_ = zw.Close()
		return nil, err
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

const maxChunkBytes = 32 << 20

func decompressPayload(data []byte, codec uint8) ([]byte, error) {
	if codec == CodecRaw {
		if len(data) > maxChunkBytes {
			return nil, ErrCorruptChunk
		}
		return data, nil
	}
	if codec != CodecZlib {
		return nil, ErrUnsupported
	}
	zr, err := zlib.NewReader(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	defer zr.Close()
	raw, err := io.ReadAll(io.LimitReader(zr, maxChunkBytes+1))
	if len(raw) > maxChunkBytes {
		return nil, ErrCorruptChunk
	}
	return raw, err
}

func wrapChunk(magic [3]byte, rawBytes []byte) ([]byte, uint8, error) {
	if len(rawBytes) > maxChunkBytes {
		return nil, 0, ErrCorruptChunk
	}
	compressed, err := compressPayload(rawBytes, CodecZlib)
	if err != nil {
		return nil, 0, err
	}
	codec := CodecZlib
	payload := compressed
	if len(compressed) >= len(rawBytes) {
		codec = CodecRaw
		payload = rawBytes
	}
	out := make([]byte, 0, 5+len(payload))
	out = append(out, magic[:]...)
	out = append(out, chunkVersion, codec)
	out = append(out, payload...)
	return out, codec, nil
}

func unwrapChunk(magic [3]byte, data []byte) ([]byte, error) {
	if len(data) < 5 || data[0] != magic[0] || data[1] != magic[1] || data[2] != magic[2] {
		return nil, ErrCorruptChunk
	}
	if data[3] != chunkVersion {
		return nil, ErrUnsupported
	}
	return decompressPayload(data[5:], data[4])
}

func putVarint(buf *bytes.Buffer, v int64) {
	var tmp [binary.MaxVarintLen64]byte
	buf.Write(tmp[:binary.PutVarint(tmp[:], v)])
}

func putUvarint(buf *bytes.Buffer, v uint64) {
	var tmp [binary.MaxVarintLen64]byte
	buf.Write(tmp[:binary.PutUvarint(tmp[:], v)])
}

func readVarint(r *bytes.Reader) (int64, error) {
	v, err := binary.ReadVarint(r)
	if err != nil {
		return 0, ErrCorruptChunk
	}
	return v, nil
}

func readUvarint(r *bytes.Reader) (uint64, error) {
	v, err := binary.ReadUvarint(r)
	if err != nil {
		return 0, ErrCorruptChunk
	}
	return v, nil
}

func encodeDoD(buf *bytes.Buffer, vals []int64) {
	var prev, prevDelta int64
	for i, v := range vals {
		if i == 0 {
			putVarint(buf, v)
			prev = v
			prevDelta = 0
			continue
		}
		d := v - prev
		if i == 1 {
			putVarint(buf, d)
		} else {
			putVarint(buf, d-prevDelta)
		}
		prev = v
		prevDelta = d
	}
}

func decodeDoD(r *bytes.Reader, n int) ([]int64, error) {
	out := make([]int64, n)
	var prev, prevDelta int64
	for i := 0; i < n; i++ {
		x, err := readVarint(r)
		if err != nil {
			return nil, err
		}
		if i == 0 {
			out[i] = x
			prev = x
			continue
		}
		d := x
		if i > 1 {
			d = prevDelta + x
		}
		cur := prev + d
		out[i] = cur
		prev = cur
		prevDelta = d
	}
	return out, nil
}

func encodeDelta(buf *bytes.Buffer, vals []int64) {
	var prev int64
	for i, v := range vals {
		if i == 0 {
			putVarint(buf, v)
		} else {
			putVarint(buf, v-prev)
		}
		prev = v
	}
}

func decodeDelta(r *bytes.Reader, n int) ([]int64, error) {
	out := make([]int64, n)
	var prev int64
	for i := 0; i < n; i++ {
		x, err := readVarint(r)
		if err != nil {
			return nil, err
		}
		if i == 0 {
			out[i] = x
		} else {
			out[i] = prev + x
		}
		prev = out[i]
	}
	return out, nil
}

func floatToX10(v float64) int64 {
	return int64(math.Round(v * 10))
}
