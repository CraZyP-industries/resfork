package hfs

import _ "embed"

//go:embed scsi68k.bin
var embeddedSCSI68kDriver []byte

// BuiltinSCSI68kDriver returns a copy of the embedded clean-room 68k + PowerPC
// (SCSI Manager 4.3) SCSI disk driver binary (built from drivers/scsi68k/scsi68k.s).
func BuiltinSCSI68kDriver() []byte {
	out := make([]byte, len(embeddedSCSI68kDriver))
	copy(out, embeddedSCSI68kDriver)
	return out
}
