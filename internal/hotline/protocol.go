package hotline

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
)

const (
	// Protocol magics
	magicTRTP = "TRTP"
	magicHTXF = "HTXF"
	magicHTRK = "HTRK"
	magicFILP = "FILP"

	// Transaction types
	tranLogin            uint16 = 107
	tranShowAgreement    uint16 = 109
	tranAgreed           uint16 = 121
	tranGetFileNameList  uint16 = 200
	tranDownloadFile     uint16 = 202
	tranSetClientUserInf uint16 = 304

	// Field IDs
	fieldErrorText        uint16 = 100
	fieldData             uint16 = 101
	fieldUserName         uint16 = 102
	fieldUserIconID       uint16 = 104
	fieldUserLogin        uint16 = 105
	fieldUserPassword     uint16 = 106
	fieldRefNum           uint16 = 107
	fieldTransferSize     uint16 = 108
	fieldVersion          uint16 = 160
	fieldServerName       uint16 = 162
	fieldFileNameWithInfo uint16 = 200
	fieldFileName         uint16 = 201
	fieldFilePath         uint16 = 202
	fieldFileSize         uint16 = 207

	maxTransactionBytes = 16 << 20
)

type field struct {
	ID   uint16
	Data []byte
}

type transaction struct {
	Flags     uint8
	IsReply   uint8
	Type      uint16
	ID        uint32
	ErrorCode uint32
	Fields    []field
}

func intField(id uint16, v uint32) field {
	if v <= 0xffff {
		var b [2]byte
		binary.BigEndian.PutUint16(b[:], uint16(v))
		return field{ID: id, Data: b[:]}
	}
	var b [4]byte
	binary.BigEndian.PutUint32(b[:], v)
	return field{ID: id, Data: b[:]}
}

func strField(id uint16, s string) field {
	return field{ID: id, Data: []byte(s)}
}

func binField(id uint16, b []byte) field {
	return field{ID: id, Data: b}
}

// xorEncode applies Hotline's bytewise 0xFF XOR obfuscation used for login/password.
func xorEncode(s string) []byte {
	b := []byte(s)
	out := make([]byte, len(b))
	for i, c := range b {
		out[i] = c ^ 0xFF
	}
	return out
}

func decodeUint(b []byte) uint32 {
	switch len(b) {
	case 2:
		return uint32(binary.BigEndian.Uint16(b))
	case 4:
		return binary.BigEndian.Uint32(b)
	default:
		return 0
	}
}

func (t *transaction) getField(id uint16) ([]byte, bool) {
	for _, f := range t.Fields {
		if f.ID == id {
			return f.Data, true
		}
	}
	return nil, false
}

func (t *transaction) getAllFields(id uint16) [][]byte {
	var out [][]byte
	for _, f := range t.Fields {
		if f.ID == id {
			out = append(out, f.Data)
		}
	}
	return out
}

func encodeFields(fields []field) ([]byte, error) {
	if len(fields) == 0 {
		return []byte{0, 0}, nil
	}
	if len(fields) > 0xffff {
		return nil, errors.New("too many transaction fields")
	}
	var buf bytes.Buffer
	var hdr [2]byte
	binary.BigEndian.PutUint16(hdr[:], uint16(len(fields)))
	buf.Write(hdr[:])
	for _, f := range fields {
		if len(f.Data) > 0xffff {
			return nil, fmt.Errorf("field %d too large (%d bytes)", f.ID, len(f.Data))
		}
		var fh [4]byte
		binary.BigEndian.PutUint16(fh[0:2], f.ID)
		binary.BigEndian.PutUint16(fh[2:4], uint16(len(f.Data)))
		buf.Write(fh[:])
		buf.Write(f.Data)
	}
	return buf.Bytes(), nil
}

func decodeFields(data []byte) ([]field, error) {
	if len(data) == 0 {
		return nil, nil
	}
	if len(data) < 2 {
		return nil, errors.New("truncated parameter list")
	}
	count := int(binary.BigEndian.Uint16(data[0:2]))
	off := 2
	out := make([]field, 0, count)
	for i := 0; i < count; i++ {
		if off+4 > len(data) {
			return nil, errors.New("truncated field header")
		}
		id := binary.BigEndian.Uint16(data[off : off+2])
		sz := int(binary.BigEndian.Uint16(data[off+2 : off+4]))
		off += 4
		if off+sz > len(data) {
			return nil, errors.New("truncated field data")
		}
		d := make([]byte, sz)
		copy(d, data[off:off+sz])
		off += sz
		out = append(out, field{ID: id, Data: d})
	}
	return out, nil
}

func writeTransaction(w io.Writer, t transaction) error {
	payload, err := encodeFields(t.Fields)
	if err != nil {
		return err
	}
	var hdr [20]byte
	hdr[0] = t.Flags
	hdr[1] = t.IsReply
	binary.BigEndian.PutUint16(hdr[2:4], t.Type)
	binary.BigEndian.PutUint32(hdr[4:8], t.ID)
	binary.BigEndian.PutUint32(hdr[8:12], t.ErrorCode)
	binary.BigEndian.PutUint32(hdr[12:16], uint32(len(payload)))
	binary.BigEndian.PutUint32(hdr[16:20], uint32(len(payload)))
	if _, err := w.Write(hdr[:]); err != nil {
		return err
	}
	if len(payload) > 0 {
		if _, err := w.Write(payload); err != nil {
			return err
		}
	}
	return nil
}

// readTransaction reads a possibly multi-part transaction from r.
func readTransaction(r io.Reader) (transaction, error) {
	var hdr [20]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		return transaction{}, err
	}
	t := transaction{
		Flags:     hdr[0],
		IsReply:   hdr[1],
		Type:      binary.BigEndian.Uint16(hdr[2:4]),
		ID:        binary.BigEndian.Uint32(hdr[4:8]),
		ErrorCode: binary.BigEndian.Uint32(hdr[8:12]),
	}
	totalSize := binary.BigEndian.Uint32(hdr[12:16])
	dataSize := binary.BigEndian.Uint32(hdr[16:20])
	if totalSize > maxTransactionBytes || dataSize > maxTransactionBytes || dataSize > totalSize {
		return transaction{}, fmt.Errorf("invalid transaction size total=%d part=%d", totalSize, dataSize)
	}
	buf := make([]byte, 0, totalSize)
	if dataSize > 0 {
		part := make([]byte, dataSize)
		if _, err := io.ReadFull(r, part); err != nil {
			return transaction{}, err
		}
		buf = append(buf, part...)
	}
	for uint32(len(buf)) < totalSize {
		var nextHdr [20]byte
		if _, err := io.ReadFull(r, nextHdr[:]); err != nil {
			return transaction{}, err
		}
		partSize := binary.BigEndian.Uint32(nextHdr[16:20])
		if partSize == 0 || uint32(len(buf))+partSize > totalSize {
			return transaction{}, fmt.Errorf("invalid continuation part size %d", partSize)
		}
		part := make([]byte, partSize)
		if _, err := io.ReadFull(r, part); err != nil {
			return transaction{}, err
		}
		buf = append(buf, part...)
	}
	fields, err := decodeFields(buf)
	if err != nil {
		return transaction{}, err
	}
	t.Fields = fields
	return t, nil
}

// EncodeFilePath encodes folder path segments into Hotline's Field 202 binary format.
func EncodeFilePath(parts []string) ([]byte, error) {
	if len(parts) == 0 {
		return nil, nil
	}
	if len(parts) > 0xffff {
		return nil, errors.New("path too deep")
	}
	var buf bytes.Buffer
	var cnt [2]byte
	binary.BigEndian.PutUint16(cnt[:], uint16(len(parts)))
	buf.Write(cnt[:])
	for _, p := range parts {
		if len(p) == 0 || len(p) > 255 {
			return nil, fmt.Errorf("invalid path segment %q", p)
		}
		buf.Write([]byte{0, 0, byte(len(p))})
		buf.WriteString(p)
	}
	return buf.Bytes(), nil
}
