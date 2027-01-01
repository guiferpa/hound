package naive

import (
	"bytes"
	"errors"
	"testing"
)

func TestRecordRoundTrip(t *testing.T) {
	tests := []struct {
		name string
		rec  record
		line string
	}{
		{"put", record{opPut, []byte("key"), []byte("value")}, "PUT 6b6579 76616c7565\n"},
		{"put empty value", record{opPut, []byte("k"), []byte{}}, "PUT 6b \n"},
		{"put binary", record{opPut, []byte{0x00, '\n', 0xff}, []byte(" ")}, "PUT 000aff 20\n"},
		{"delete", record{opDel, []byte("key"), nil}, "DEL 6b6579\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			line := tt.rec.encode()
			if string(line) != tt.line {
				t.Fatalf("encode = %q, want %q", line, tt.line)
			}
			got, err := decodeRecord(line)
			if err != nil {
				t.Fatalf("decode: %v", err)
			}
			if got.op != tt.rec.op || !bytes.Equal(got.key, tt.rec.key) || !bytes.Equal(got.value, tt.rec.value) {
				t.Fatalf("decode = %+v, want %+v", got, tt.rec)
			}
			if (got.value == nil) != (tt.rec.value == nil) {
				t.Fatalf("decode value nil = %v, want %v", got.value == nil, tt.rec.value == nil)
			}
		})
	}
}

func TestDecodeRecordRejectsCorruptLines(t *testing.T) {
	lines := map[string]string{
		"missing newline":    "PUT 6b 76",
		"empty line":         "\n",
		"unknown op":         "GET 6b\n",
		"lowercase op":       "put 6b 76\n",
		"put without value":  "PUT 6b\n",
		"delete with value":  "DEL 6b 76\n",
		"extra field":        "PUT 6b 76 76\n",
		"double space":       "PUT  6b 76\n",
		"odd hex":            "PUT 6 76\n",
		"non-hex key":        "PUT zz 76\n",
		"non-hex value":      "PUT 6b zz\n",
		"empty key":          "DEL \n",
		"half of a put line": "PUT 6b65",
	}
	for name, line := range lines {
		t.Run(name, func(t *testing.T) {
			if _, err := decodeRecord([]byte(line)); !errors.Is(err, ErrCorrupt) {
				t.Fatalf("decode(%q) error = %v, want ErrCorrupt", line, err)
			}
		})
	}
}
