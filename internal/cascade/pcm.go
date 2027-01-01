package cascade

import (
	"encoding/binary"
	"fmt"
	"math"
)

// WrapWAV24kMono wraps raw 24kHz 16-bit signed little-endian mono PCM in a
// standard RIFF/WAVE header.
func WrapWAV24kMono(pcm []byte) []byte {
	return wrapWAV24kMono(pcm)
}

// ResamplePCM16 linearly resamples 16-bit signed little-endian mono PCM from
// fromRate Hz to toRate Hz. Returns pcm unchanged when rates match or inputs
// are empty.
func ResamplePCM16(pcm []byte, fromRate, toRate int) []byte {
	if len(pcm) < 2 || fromRate <= 0 || toRate <= 0 || fromRate == toRate {
		return pcm
	}
	inSamples := len(pcm) / 2
	outSamples := int(math.Round(float64(inSamples) * float64(toRate) / float64(fromRate)))
	if outSamples <= 0 {
		return nil
	}
	out := make([]byte, outSamples*2)
	ratio := float64(fromRate) / float64(toRate)
	for i := 0; i < outSamples; i++ {
		srcPos := float64(i) * ratio
		idx := int(srcPos)
		frac := srcPos - float64(idx)
		s0 := int16(binary.LittleEndian.Uint16(pcm[idx*2 : idx*2+2]))
		s1 := s0
		if idx+1 < inSamples {
			s1 = int16(binary.LittleEndian.Uint16(pcm[(idx+1)*2 : (idx+1)*2+2]))
		}
		interp := float64(s0)*(1.0-frac) + float64(s1)*frac
		if interp > 32767 {
			interp = 32767
		} else if interp < -32768 {
			interp = -32768
		}
		binary.LittleEndian.PutUint16(out[i*2:i*2+2], uint16(int16(math.Round(interp))))
	}
	return out
}

// ReadWAVToPCM24k decodes a 16-bit PCM WAV file into 24kHz 16-bit signed
// little-endian mono PCM (downmixing multi-channel audio and resampling when
// needed).
func ReadWAVToPCM24k(data []byte) ([]byte, error) {
	if len(data) < 44 || string(data[0:4]) != "RIFF" || string(data[8:12]) != "WAVE" {
		return nil, fmt.Errorf("wav: invalid RIFF/WAVE header")
	}
	var (
		audioFormat   uint16
		channels      uint16
		sampleRate    uint32
		bitsPerSample uint16
		pcmData       []byte
		foundFmt      bool
	)
	off := 12
	for off+8 <= len(data) {
		chunkID := string(data[off : off+4])
		chunkSize := int(binary.LittleEndian.Uint32(data[off+4 : off+8]))
		off += 8
		if chunkSize < 0 || off+chunkSize > len(data) {
			return nil, fmt.Errorf("wav: truncated %q chunk", chunkID)
		}
		switch chunkID {
		case "fmt ":
			if chunkSize < 16 {
				return nil, fmt.Errorf("wav: fmt chunk too small")
			}
			audioFormat = binary.LittleEndian.Uint16(data[off : off+2])
			channels = binary.LittleEndian.Uint16(data[off+2 : off+4])
			sampleRate = binary.LittleEndian.Uint32(data[off+4 : off+8])
			bitsPerSample = binary.LittleEndian.Uint16(data[off+14 : off+16])
			foundFmt = true
		case "data":
			pcmData = data[off : off+chunkSize]
		}
		off += chunkSize
		if chunkSize%2 == 1 && off < len(data) {
			off++
		}
	}
	if !foundFmt || pcmData == nil {
		return nil, fmt.Errorf("wav: missing fmt or data chunk")
	}
	if audioFormat != 1 {
		return nil, fmt.Errorf("wav: unsupported audio format %d (want PCM=1)", audioFormat)
	}
	if bitsPerSample != 16 {
		return nil, fmt.Errorf("wav: unsupported bit depth %d (want 16)", bitsPerSample)
	}
	if channels == 0 || sampleRate == 0 {
		return nil, fmt.Errorf("wav: invalid channels=%d sample_rate=%d", channels, sampleRate)
	}

	// Downmix multi-channel PCM16 to mono if needed.
	mono := pcmData
	if channels > 1 {
		frameBytes := int(channels) * 2
		frames := len(pcmData) / frameBytes
		mono = make([]byte, frames*2)
		for i := 0; i < frames; i++ {
			var sum int32
			for ch := 0; ch < int(channels); ch++ {
				pos := i*frameBytes + ch*2
				sum += int32(int16(binary.LittleEndian.Uint16(pcmData[pos : pos+2])))
			}
			avg := int16(sum / int32(channels))
			binary.LittleEndian.PutUint16(mono[i*2:i*2+2], uint16(avg))
		}
	}
	return ResamplePCM16(mono, int(sampleRate), sampleRate24k), nil
}

// resolveSpeechAPIKey resolves an API key from explicit value, key file, env
// var, or provider default env var.
func resolveSpeechAPIKey(apiKey, apiKeyFile, apiKeyEnv, defaultEnv string) (string, error) {
	if apiKeyEnv == "" && apiKeyFile == "" && apiKey == "" {
		apiKeyEnv = defaultEnv
	}
	return llmResolveKey(apiKey, apiKeyFile, apiKeyEnv)
}
