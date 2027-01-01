package apple2

// crc16XMODEM computes the CRC-16/XMODEM (poly 0x1021, MSB-first, no final XOR)
// used throughout ShrinkIt / NuFX archives.
func crc16XMODEM(init uint16, data []byte) uint16 {
	crc := init
	for _, b := range data {
		crc ^= uint16(b) << 8
		for i := 0; i < 8; i++ {
			if crc&0x8000 != 0 {
				crc = (crc << 1) ^ 0x1021
			} else {
				crc <<= 1
			}
		}
	}
	return crc
}
