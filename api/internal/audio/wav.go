// Package audio holds the small amount of WAV handling the harnesses need.
// It is not used by the product path: the browser captures PCM and the API
// receives it over the websocket.
package audio

import (
	"encoding/binary"
	"fmt"
	"os"
	"time"
)

// ReadPCM16 reads a RIFF/WAVE file with 16-bit PCM and returns mono samples.
func ReadPCM16(path string) ([]int16, int, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, 0, err
	}
	if len(raw) < 44 || string(raw[0:4]) != "RIFF" || string(raw[8:12]) != "WAVE" {
		return nil, 0, fmt.Errorf("%s is not a WAV file", path)
	}

	var (
		sampleRate = 16000
		channels   = 1
		bits       = 16
		data       []byte
	)

	for off := 12; off+8 <= len(raw); {
		id := string(raw[off : off+4])
		size := int(binary.LittleEndian.Uint32(raw[off+4 : off+8]))
		body := off + 8
		end := body + size
		if end > len(raw) {
			end = len(raw)
		}
		switch id {
		case "fmt ":
			if end-body >= 16 {
				channels = int(binary.LittleEndian.Uint16(raw[body+2 : body+4]))
				sampleRate = int(binary.LittleEndian.Uint32(raw[body+4 : body+8]))
				bits = int(binary.LittleEndian.Uint16(raw[body+14 : body+16]))
			}
		case "data":
			data = raw[body:end]
		}
		off = end + (size & 1) // chunks are word-aligned
	}

	if data == nil {
		return nil, 0, fmt.Errorf("%s has no data chunk", path)
	}
	if bits != 16 {
		return nil, 0, fmt.Errorf("%s is %d-bit; 16-bit PCM is required", path, bits)
	}
	if channels < 1 {
		channels = 1
	}

	frames := len(data) / 2
	samples := make([]int16, 0, frames/channels+1)
	for i := 0; i+1 < len(data); i += 2 * channels {
		sum := 0
		for c := 0; c < channels && i+2*c+1 < len(data); c++ {
			sum += int(int16(binary.LittleEndian.Uint16(data[i+2*c:])))
		}
		samples = append(samples, int16(sum/channels))
	}
	return samples, sampleRate, nil
}

// Duration is how much speech the clip contains.
func Duration(pcm []int16, sampleRate int) time.Duration {
	if sampleRate <= 0 {
		return 0
	}
	return time.Duration(float64(len(pcm)) / float64(sampleRate) * float64(time.Second))
}

// EncodePCM16WAV wraps raw little-endian PCM16 bytes in a RIFF/WAVE header
// (mono). Speaker verification forwards the gateway's raw PCM this way; an odd
// trailing byte is dropped rather than emitted as a half sample.
func EncodePCM16WAV(pcm []byte, sampleRate int) []byte {
	if sampleRate <= 0 {
		sampleRate = 16000
	}
	dataSize := len(pcm) &^ 1
	buf := make([]byte, 44+dataSize)

	copy(buf[0:4], "RIFF")
	binary.LittleEndian.PutUint32(buf[4:], uint32(36+dataSize))
	copy(buf[8:12], "WAVE")
	copy(buf[12:16], "fmt ")
	binary.LittleEndian.PutUint32(buf[16:], 16)
	binary.LittleEndian.PutUint16(buf[20:], 1) // PCM
	binary.LittleEndian.PutUint16(buf[22:], 1) // mono
	binary.LittleEndian.PutUint32(buf[24:], uint32(sampleRate))
	binary.LittleEndian.PutUint32(buf[28:], uint32(sampleRate*2))
	binary.LittleEndian.PutUint16(buf[32:], 2)
	binary.LittleEndian.PutUint16(buf[34:], 16)
	copy(buf[36:40], "data")
	binary.LittleEndian.PutUint32(buf[40:], uint32(dataSize))
	copy(buf[44:], pcm[:dataSize])
	return buf
}

// WritePCM16WAV writes mono 16-bit PCM as a WAV file. The harness uses it so the
// synthesized reply can be listened to, which is the only honest way to judge a
// voice.
func WritePCM16WAV(path string, pcm []int16, sampleRate int) error {
	raw := make([]byte, len(pcm)*2)
	for i, s := range pcm {
		binary.LittleEndian.PutUint16(raw[i*2:], uint16(s))
	}
	return os.WriteFile(path, EncodePCM16WAV(raw, sampleRate), 0o644)
}
