package naive

import (
	"bytes"
	"encoding/hex"
	"errors"
)

// ErrCorrupt reports a log line that does not decode as a record: a torn
// write, a foreign byte, or interleaved writers.
var ErrCorrupt = errors.New("naive: corrupt record")

// op is the operation a record applies.
type op string

const (
	opPut op = "PUT"
	opDel op = "DEL"
)

// record is one line of the append-only log:
//
//	PUT <hex key> <hex value>\n
//	DEL <hex key>\n
//
// Keys and values are hex-encoded so that any byte, newline included, fits
// in a text line. Fields are separated by exactly one space.
type record struct {
	op    op
	key   []byte
	value []byte // nil for opDel
}

// encode returns the record as a newline-terminated log line.
func (r record) encode() []byte {
	n := len(r.op) + 1 + hex.EncodedLen(len(r.key)) + 1
	if r.op == opPut {
		n += 1 + hex.EncodedLen(len(r.value))
	}
	line := make([]byte, 0, n)
	line = append(line, r.op...)
	line = append(line, ' ')
	line = hex.AppendEncode(line, r.key)
	if r.op == opPut {
		line = append(line, ' ')
		line = hex.AppendEncode(line, r.value)
	}
	return append(line, '\n')
}

// decodeRecord parses one log line, with its trailing newline. A line missing
// the newline is a write that never finished, so it is corrupt too.
func decodeRecord(line []byte) (record, error) {
	body, ok := bytes.CutSuffix(line, []byte{'\n'})
	if !ok {
		return record{}, ErrCorrupt
	}
	fields := bytes.Split(body, []byte{' '})

	var r record
	switch op(fields[0]) {
	case opPut:
		if len(fields) != 3 {
			return record{}, ErrCorrupt
		}
		r.op = opPut
	case opDel:
		if len(fields) != 2 {
			return record{}, ErrCorrupt
		}
		r.op = opDel
	default:
		return record{}, ErrCorrupt
	}

	var err error
	if r.key, err = hex.AppendDecode(nil, fields[1]); err != nil || len(r.key) == 0 {
		return record{}, ErrCorrupt
	}
	if r.op == opPut {
		// Non-nil even when empty: an empty value is a real value.
		if r.value, err = hex.AppendDecode([]byte{}, fields[2]); err != nil {
			return record{}, ErrCorrupt
		}
	}
	return r, nil
}
