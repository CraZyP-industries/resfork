package rsrc

import (
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"strings"

	"github.com/CraZyP-industries/resfork/internal/hfs"
)

// MaxSoundWAVBytes caps the decoded WAV output size for a single 'snd ' preview.
const MaxSoundWAVBytes = 8 * 1024 * 1024

const (
	sndCmdSound  uint16 = 0x8050 // soundCmd with dataOffsetFlag
	sndCmdBuffer uint16 = 0x8051 // bufferCmd with dataOffsetFlag

	sndEncodeStd uint8 = 0x00 // stdSH: Standard Sound Header
	sndEncodeExt uint8 = 0xFF // extSH: Extended Sound Header
	sndEncodeCmp uint8 = 0xFE // cmpSH: Compressed Sound Header
)

// SoundInfo represents a decoded Classic Mac 'snd ' resource preview.
type SoundInfo struct {
	ID            int16  `json:"id"`
	Name          string `json:"name,omitempty"`
	SampleRate    int    `json:"sample_rate"`
	Channels      int    `json:"channels"`
	BitsPerSample int    `json:"bits_per_sample"`
	DurationMS    int    `json:"duration_ms"`
	WAVDataURL    string `json:"wav_data_url,omitempty"`
	Note          string `json:"note,omitempty"`
}

// DecodeSound parses a Classic Mac Sound Manager 'snd ' resource (Format 1 or
// Format 2) and encodes uncompressed stdSH/extSH PCM audio into a RIFF WAVE
// base64 data URL. Compressed (cmpSH) or oversized sounds return metadata with
// an explanatory Note rather than failing.
func DecodeSound(id int16, name string, data []byte) (SoundInfo, error) {
	if len(data) < 6 {
		return SoundInfo{}, errors.New("rsrc: snd resource too short")
	}
	format := binary.BigEndian.Uint16(data[0:2])
	var pos int
	var numCommands int

	switch format {
	case 1:
		numModifiers := int(binary.BigEndian.Uint16(data[2:4]))
		pos = 4 + numModifiers*6
		if pos+2 > len(data) {
			return SoundInfo{}, errors.New("rsrc: snd format 1 modifiers exceed resource bounds")
		}
		numCommands = int(binary.BigEndian.Uint16(data[pos : pos+2]))
		pos += 2
	case 2:
		// data[2:4] is refCount (unused).
		numCommands = int(binary.BigEndian.Uint16(data[4:6]))
		pos = 6
	default:
		return SoundInfo{}, fmt.Errorf("rsrc: unsupported snd format %d", format)
	}

	if numCommands <= 0 {
		return SoundInfo{}, errors.New("rsrc: snd has no commands")
	}

	var headerOff uint32
	found := false
	for i := 0; i < numCommands; i++ {
		if pos+8 > len(data) {
			return SoundInfo{}, errors.New("rsrc: snd command list truncated")
		}
		cmd := binary.BigEndian.Uint16(data[pos : pos+2])
		param2 := binary.BigEndian.Uint32(data[pos+4 : pos+8])
		pos += 8
		if cmd == sndCmdBuffer || cmd == sndCmdSound {
			headerOff = param2
			found = true
			break
		}
	}
	if !found {
		return SoundInfo{}, errors.New("rsrc: snd contains no bufferCmd or soundCmd")
	}

	if uint64(headerOff)+22 > uint64(len(data)) {
		return SoundInfo{}, errors.New("rsrc: snd sound header out of bounds")
	}
	hdr := data[headerOff:]
	sampleRateFixed := binary.BigEndian.Uint32(hdr[8:12])
	rateHz := float64(sampleRateFixed) / 65536.0
	sampleRate := int(math.Round(rateHz))
	encode := hdr[20]

	switch encode {
	case sndEncodeStd:
		if sampleRate <= 0 {
			return SoundInfo{}, errors.New("rsrc: snd stdSH has zero sample rate")
		}
		numBytes := uint64(binary.BigEndian.Uint32(hdr[4:8]))
		if numBytes == 0 {
			return SoundInfo{}, errors.New("rsrc: snd stdSH has zero length")
		}
		if 22+numBytes > uint64(len(hdr)) {
			return SoundInfo{}, errors.New("rsrc: snd stdSH sample data truncated")
		}
		durationMS := int(math.Round(float64(numBytes) * 1000.0 / rateHz))
		info := SoundInfo{
			ID:            id,
			Name:          name,
			SampleRate:    sampleRate,
			Channels:      1,
			BitsPerSample: 8,
			DurationMS:    durationMS,
		}
		if 44+numBytes > MaxSoundWAVBytes {
			info.Note = "exceeds 8 MiB WAV preview limit"
			return info, nil
		}
		wav := EncodeWAV(hdr[22:22+numBytes], sampleRate, 1, 8)
		info.WAVDataURL = "data:audio/wav;base64," + base64.StdEncoding.EncodeToString(wav)
		return info, nil

	case sndEncodeExt:
		if len(hdr) < 64 {
			return SoundInfo{}, errors.New("rsrc: snd extSH header truncated")
		}
		if sampleRate <= 0 {
			return SoundInfo{}, errors.New("rsrc: snd extSH has zero sample rate")
		}
		numChannels := int(binary.BigEndian.Uint32(hdr[4:8]))
		if numChannels != 1 && numChannels != 2 {
			return SoundInfo{}, fmt.Errorf("rsrc: snd extSH unsupported channel count %d", numChannels)
		}
		numFrames := uint64(binary.BigEndian.Uint32(hdr[22:26]))
		if numFrames == 0 {
			return SoundInfo{}, errors.New("rsrc: snd extSH has zero frames")
		}
		sampleSize := int(binary.BigEndian.Uint16(hdr[48:50]))
		if sampleSize != 8 && sampleSize != 16 {
			return SoundInfo{}, fmt.Errorf("rsrc: snd extSH unsupported sample size %d", sampleSize)
		}
		bytesPerSample := uint64(sampleSize / 8)
		pcmLen := numFrames * uint64(numChannels) * bytesPerSample
		if pcmLen/uint64(numChannels)/bytesPerSample != numFrames {
			return SoundInfo{}, errors.New("rsrc: snd extSH sample size overflow")
		}
		if 64+pcmLen > uint64(len(hdr)) {
			return SoundInfo{}, errors.New("rsrc: snd extSH sample data truncated")
		}
		durationMS := int(math.Round(float64(numFrames) * 1000.0 / rateHz))
		info := SoundInfo{
			ID:            id,
			Name:          name,
			SampleRate:    sampleRate,
			Channels:      numChannels,
			BitsPerSample: sampleSize,
			DurationMS:    durationMS,
		}
		if 44+pcmLen > MaxSoundWAVBytes {
			info.Note = "exceeds 8 MiB WAV preview limit"
			return info, nil
		}
		rawPCM := hdr[64 : 64+pcmLen]
		pcm := rawPCM
		if sampleSize == 16 {
			// Classic Mac 16-bit PCM is big-endian signed; RIFF WAV requires little-endian signed.
			pcm = make([]byte, len(rawPCM))
			for i := 0; i+1 < len(rawPCM); i += 2 {
				pcm[i] = rawPCM[i+1]
				pcm[i+1] = rawPCM[i]
			}
		}
		wav := EncodeWAV(pcm, sampleRate, numChannels, sampleSize)
		info.WAVDataURL = "data:audio/wav;base64," + base64.StdEncoding.EncodeToString(wav)
		return info, nil

	case sndEncodeCmp:
		info := SoundInfo{
			ID:         id,
			Name:       name,
			SampleRate: sampleRate,
			Note:       "compressed audio (MACE/IMA4) not decoded",
		}
		if len(hdr) >= 64 {
			if ch := int(binary.BigEndian.Uint32(hdr[4:8])); ch >= 1 && ch <= 2 {
				info.Channels = ch
			}
			if bits := int(binary.BigEndian.Uint16(hdr[62:64])); bits > 0 && bits <= 32 {
				info.BitsPerSample = bits
			}
			fmtTag := strings.TrimSpace(hfs.DecodeMacRoman(hdr[40:44]))
			compID := int16(binary.BigEndian.Uint16(hdr[56:58]))
			switch {
			case fmtTag != "" && isPrintableASCII(fmtTag):
				info.Note = fmt.Sprintf("compressed audio (%s) not decoded", fmtTag)
			case compID == 3:
				info.Note = "compressed audio (MACE 3:1) not decoded"
			case compID == 4:
				info.Note = "compressed audio (MACE 6:1) not decoded"
			}
		}
		return info, nil

	default:
		return SoundInfo{}, fmt.Errorf("rsrc: unknown snd header encoding 0x%02x", encode)
	}
}

func isPrintableASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < 0x20 || s[i] > 0x7E {
			return false
		}
	}
	return len(s) > 0
}

// EncodeWAV wraps raw PCM sample bytes (8-bit unsigned or 16-bit little-endian
// signed) in a standard 44-byte RIFF WAVE header.
func EncodeWAV(pcm []byte, sampleRate, channels, bitsPerSample int) []byte {
	dataLen := uint32(len(pcm))
	blockAlign := uint16(channels * (bitsPerSample / 8))
	byteRate := uint32(sampleRate) * uint32(blockAlign)

	out := make([]byte, 44+len(pcm))
	copy(out[0:4], "RIFF")
	binary.LittleEndian.PutUint32(out[4:8], 36+dataLen)
	copy(out[8:12], "WAVE")
	copy(out[12:16], "fmt ")
	binary.LittleEndian.PutUint32(out[16:20], 16)
	binary.LittleEndian.PutUint16(out[20:22], 1) // PCM
	binary.LittleEndian.PutUint16(out[22:24], uint16(channels))
	binary.LittleEndian.PutUint32(out[24:28], uint32(sampleRate))
	binary.LittleEndian.PutUint32(out[28:32], byteRate)
	binary.LittleEndian.PutUint16(out[32:34], blockAlign)
	binary.LittleEndian.PutUint16(out[34:36], uint16(bitsPerSample))
	copy(out[36:40], "data")
	binary.LittleEndian.PutUint32(out[40:44], dataLen)
	copy(out[44:], pcm)
	return out
}
